"""NSM: configure network security monitoring VMs at experiment start.

In pre-start this app gives each listed VM, built from the phenix-images
kali-purple image (Malcolm plus parseus), an /etc/phenix/nsm.env that the image
reads on first boot: the interface to sniff, Malcolm's admin login and ICS
parsers, and parseus's integrations, web UI address and ports. Suricata (with the Emerging
Threats Open rules), Zeek and Arkime then capture on that interface.
"""

import re
from pathlib import Path
from typing import Final

from box import Box
from pydantic import BaseModel, ConfigDict, model_validator

from phenix_apps.apps import AppBase
from phenix_apps.apps.nsm.models import (
    HostSpec,
    MalcolmSpec,
    NsmMetadata,
    ParseusSpec,
)
from phenix_apps.common import utils
from phenix_apps.common.base import LINUX_OS_TYPES
from phenix_apps.common.error import AppError
from phenix_apps.common.logger import logger
from phenix_apps.common.metadata import parse_metadata

NSM_ENV: Final[str] = "/etc/phenix/nsm.env"
# The image sources nsm.env as KEY=VALUE lines.
ENV_KEY: Final[re.Pattern[str]] = re.compile(r"[A-Z][A-Z0-9_]*")


class HostPlan(BaseModel):
    """The nsm.env settings for one VM."""

    # hide_input_in_errors: an env value may be Malcolm's password.
    model_config = ConfigDict(frozen=True, extra="forbid", hide_input_in_errors=True)

    hostname: str
    env: dict[str, str]

    @model_validator(mode="after")
    def _check(self) -> "HostPlan":
        # The hostname names the file in the experiment directory as well as the VM.
        try:
            utils.validate_hostname(self.hostname)
        except AppError as ex:
            raise ValueError(str(ex)) from None
        for key, value in self.env.items():
            if not ENV_KEY.fullmatch(key):
                raise ValueError(f"'{key}' is not an nsm.env key")
            if any(c in value for c in "\n\r\0"):
                raise ValueError(f"{key} must be one line")
        return self

    def render(self) -> str:
        return "".join(f"{key}={value}\n" for key, value in self.env.items())


class Nsm(AppBase):
    def __init__(self, name: str, stage: str, dryrun: bool = False) -> None:
        super().__init__(name, stage, dryrun)

        self.config = parse_metadata(NsmMetadata, self.metadata, self.name, "app")
        self.nsm_dir = Path(self.exp_dir) / "nsm"

    def pre_start(self) -> None:
        plans = self.plan()

        if not plans:
            logger.warning(f"{self.name}: no hosts entries; nothing to configure")
            return

        self.nsm_dir.mkdir(parents=True, exist_ok=True)

        for plan in plans:
            path = utils.safe_join(self.nsm_dir, f"{plan.hostname}.env")
            path.write_text(plan.render())
            path.chmod(0o600)
            self.add_inject(
                plan.hostname,
                {
                    "src": str(path),
                    "dst": NSM_ENV,
                    "permissions": "0600",
                    "description": f"{self.name} Malcolm and parseus settings",
                },
            )
            logger.info(f"{self.name}: {plan.hostname} is configured")

    # -- planning ----------------------------------------------------------

    def plan(self) -> list[HostPlan]:
        """Return the nsm.env settings for each listed host.

        Raise one AppError that names every host with a problem.
        """

        plans = []
        problems = []
        seen: set[str] = set()

        for host in (self.app or Box()).get("hosts") or []:
            hostname = host.get("hostname")
            try:
                plans.append(self.plan_entry(host, hostname, seen))
            except (AppError, ValueError) as ex:
                detail = str(ex).replace("\n", "\n    ")
                problems.append(f"  - {hostname or '(no hostname)'}: {detail}")

        if problems:
            raise AppError(
                f"{self.name}: {len(problems)} host(s) can't be configured:\n"
                + "\n".join(problems)
            )

        return plans

    def plan_entry(self, host: Box, hostname: str | None, seen: set[str]) -> HostPlan:
        if not hostname or not self.extract_node(hostname):
            raise AppError("not in the topology")
        if hostname in seen:
            raise AppError("listed twice")
        seen.add(hostname)

        spec = parse_metadata(
            HostSpec, host.get("metadata"), hostname, f"{self.name} host"
        )
        node = self.require_node(hostname)

        # Each of these keeps nsm.env from reaching the VM, or from being read.
        os_type = self.extract_node_os_type(hostname)
        general = node.get("general") or {}
        drives = (node.get("hardware") or {}).get("drives") or []
        blocked = {
            "an external node gets no injects": node.get("external"),
            f"os_type '{os_type or 'unset'}' is not Linux": (
                os_type not in LINUX_OS_TYPES
            ),
            "it does not boot": general.get("do_not_boot"),
            "the disable-injects label blocks nsm.env": (
                "disable-injects" in (node.get("labels") or {})
            ),
            "inject_partition 0 blocks nsm.env": (
                drives and drives[0].get("inject_partition") == 0
            ),
            "snapshot false blocks nsm.env": general.get("snapshot") is False,
        }
        if why := next((why for why, hit in blocked.items() if hit), None):
            raise AppError(why)

        return self.plan_host(hostname, node, spec)

    def plan_host(self, hostname: str, node: Box, spec: HostSpec) -> HostPlan:
        interfaces = (node.get("network") or {}).get("interfaces") or []
        names = [i.get("name") for i in interfaces]
        env: dict[str, str] = {}

        if capture := spec.capture_interface or self.mirror_interface(hostname):
            env["NSM_CAPTURE_INDEX"] = str(self.interface_index(names, capture))

        malcolm: MalcolmSpec = spec.malcolm or self.config.malcolm
        env["MALCOLM_ADMIN_USER"] = malcolm.admin_user
        if malcolm.admin_password is not None:
            env["MALCOLM_ADMIN_PASSWORD"] = malcolm.admin_password
        env["MALCOLM_ICS"] = "true" if malcolm.ics else "false"
        env["MALCOLM_ICS_BEST_GUESS"] = "true" if malcolm.ics_best_guess else "false"

        parseus: ParseusSpec = spec.parseus or self.config.parseus
        env["PARSEUS_INTEGRATIONS"] = ",".join(parseus.integrations)
        env["PARSEUS_HTTP_PORT"] = str(parseus.http_port)
        env["PARSEUS_HTTPS_PORT"] = str(parseus.https_port)
        if address := self.ui_address(hostname, interfaces, capture, spec, parseus):
            env["PARSEUS_ADDRESS"] = address

        return HostPlan(hostname=hostname, env=env)

    def mirror_interface(self, hostname: str) -> str | None:
        """The interface the mirror app sends this VM's mirrored traffic to."""

        mirror = self.extract_app("mirror")
        for host in (mirror or Box()).get("hosts") or []:
            if host.get("hostname") == hostname:
                if interface := (host.get("metadata") or {}).get("interface"):
                    logger.info(
                        f"{self.name}: {hostname} captures on the mirror app's "
                        f"interface {interface}"
                    )
                    return str(interface)
        return None

    def interface_index(self, names: list, name: str) -> int:
        """The interface's 1-based position, which is how phenix's startup
        script (and the image's nsm-capture-iface) finds it in the guest."""

        if name not in names:
            raise AppError(
                f"no interface '{name}' "
                f"(it has: {', '.join(str(n) for n in names) or 'none'})"
            )
        return names.index(name) + 1

    def ui_address(
        self,
        hostname: str,
        interfaces: list,
        capture: str | None,
        spec: HostSpec,
        parseus: ParseusSpec,
    ) -> str | None:
        if spec.ui_interface:
            if spec.ui_interface == capture:
                raise AppError(f"ui_interface '{capture}' is its capture interface")
            self.interface_index([i.get("name") for i in interfaces], spec.ui_interface)
            ui = next(i for i in interfaces if i.get("name") == spec.ui_interface)
            if not self.static(ui):
                raise AppError(
                    f"ui_interface '{spec.ui_interface}' has no static address: "
                    "phenix does not set the address of a dhcp, manual or qinq "
                    "interface"
                )
            address = self.extract_node_ip(hostname, spec.ui_interface)
            return utils.validate_ipv4(
                address, f"ui_interface '{spec.ui_interface}' address"
            )

        if not parseus.expose_ui:
            return None

        for interface in interfaces:
            name = interface.get("name")
            if name != capture and self.static(interface):
                return utils.validate_ipv4(
                    interface.address, f"interface '{name}' address"
                )

        logger.warning(
            f"{self.name}: {hostname} has no static address off its capture "
            "interface; the parseus web UI stays on 127.0.0.1"
        )
        return None

    @staticmethod
    def static(interface: Box) -> bool:
        """True if phenix's startup script sets this interface's address.

        It sets no address on a dhcp, manual or qinq interface.
        """

        return (
            bool(interface.get("address"))
            and interface.get("proto") not in ("dhcp", "manual")
            and not interface.get("qinq")
        )
