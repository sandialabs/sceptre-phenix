"""Helpers for the capture commands of minimega 3.4.0 and later.

The SCORCH components use them to choose between the new per-capture options
and the older namespace-wide settings.
"""

import re
from collections.abc import Iterable, Mapping
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Final

from phenix_apps.common import utils
from phenix_apps.common.error import AppError
from phenix_apps.common.logger import logger

# A pre-release such as 3.4.0-rc1 counts, so release candidates can be tested.
MIN_CAPTURE_VERSION: Final[tuple[int, int, int]] = (3, 4, 0)

# Open vSwitch ignores a mirror added to a bridge that already has this many.
OVS_MIRROR_LIMIT: Final[int] = 32

# minimega's name for every VM or bridge, in the commands that take one.
WILDCARD: Final[str] = "all"

DEFAULT_SNAPLEN: Final[int] = 1600
MIN_SNAPLEN: Final[int] = 14
MAX_SNAPLEN: Final[int] = 262144
MAX_NAMESPACE_SNAPLEN: Final[int] = 65535

# States after which a capture no longer writes packets.
FAILED_STATES: Final[frozenset[str]] = frozenset({"failed", "orphaned"})
WARN_STATES: Final[frozenset[str]] = frozenset({"full", "stalled"})

_VERSION: Final[re.Pattern[str]] = re.compile(r"^v?(\d+)\.(\d+)\.(\d+)")

# One item of a comma-separated option value: no space, quote, comma or "#".
_NAME: Final[re.Pattern[str]] = re.compile(r"[\w.:+-]+")

# minimega and phenix accept more characters in the name of a VLAN.
VLAN_NAME_PATTERN: Final[str] = r"^[^\s\x00-\x1f\x7f-\x9f'\"\\#$,]+$"
_VLAN_NAME: Final[re.Pattern[str]] = re.compile(VLAN_NAME_PATTERN)

MAX_VLAN: Final[int] = 4095


@dataclass(frozen=True)
class CaptureSupport:
    """Whether minimega and its Python package have the 3.4.0 capture commands."""

    available: bool
    version: str = ""
    reason: str = ""

    def require(self, what: str) -> None:
        """Raise unless the capture commands exist; `what` names the feature."""

        if not self.available:
            raise RuntimeError(f"{what} {self.reason}")


def _minimum() -> str:
    return ".".join(str(n) for n in MIN_CAPTURE_VERSION)


def parse_version(answer: str) -> tuple[int, int, int] | None:
    """The version in a `minimega <version> <revision> <date>` answer."""

    fields = answer.split()
    if len(fields) < 2:
        return None

    match = _VERSION.match(fields[1])
    if not match:
        return None

    major, minor, patch = (int(n) for n in match.groups())
    return major, minor, patch


def capture_support(mm: Any) -> CaptureSupport:
    """Ask minimega for its version once and compare it with 3.4.0.

    The answers of the connected node and of every host of the namespace count,
    so the oldest decides. The connected node reads every command, but it is not
    always a host of the namespace. A version that cannot be read gives an
    unsupported result, so the old commands are used. The minimega Python package
    has its own version, so it counts too.
    """

    # the default namespace has only the connected node
    with mm.namespace("minimega") as head:
        resps = [*(mm.version() or []), *(head.version() or [])]

    answers = [
        resp.get("Response", "")
        for resp in resps
        if isinstance(resp, dict) and not resp.get("Error")
    ]
    versions = [parse_version(str(a)) for a in answers]

    if not versions or None in versions:
        shown = "; ".join(str(a).strip() for a in answers) or "no answer"
        return CaptureSupport(
            False,
            reason=(
                f"requires minimega {_minimum()} or later; cannot read the "
                f"minimega version ({shown})"
            ),
        )

    oldest = min(v for v in versions if v is not None)
    shown = ".".join(str(n) for n in oldest)

    if oldest < MIN_CAPTURE_VERSION:
        return CaptureSupport(
            False,
            version=shown,
            reason=(
                f"requires minimega {_minimum()} or later; the oldest node runs {shown}"
            ),
        )

    if not callable(getattr(mm, "capture_pcap_namespace", None)):
        return CaptureSupport(
            False,
            version=shown,
            reason=(
                f"requires the minimega Python package {_minimum()} or later; "
                "the installed one is older"
            ),
        )

    return CaptureSupport(True, version=shown)


def _numeric_vlans(nodes: Iterable[Any]) -> set[int]:
    """The VLANs that the interfaces of topology nodes give as a number."""

    values = {
        str(interface.get("vlan"))
        for node in nodes
        for interface in (node.get("network") or {}).get("interfaces") or []
    }
    ids = {int(v) for v in values if v.isascii() and v.isdigit()}
    return {i for i in ids if 1 <= i <= MAX_VLAN}


def namespace_vlans(
    explicit: Iterable[str] | None,
    aliases: Mapping[str, Any] | None,
    nodes: Iterable[Any] = (),
) -> list[str]:
    """The VLANs of a namespace capture: the ones given, else every VLAN of the
    experiment except MGMT, whose traffic is not experiment traffic.

    `aliases` has the ID of each VLAN name. It does not have a VLAN that the
    topology gives as a number, so those come from the `nodes`.
    """

    if explicit:
        return list(explicit)

    aliases = aliases or {}
    named = {str(i) for i in aliases.values()}
    vlans = sorted(a for a in aliases if a.lower() != "mgmt")
    vlans += [str(i) for i in sorted(_numeric_vlans(nodes)) if str(i) not in named]
    if not vlans:
        raise ValueError(
            "the experiment has no VLAN besides MGMT to capture; set vlans"
        )

    return vlans


def check_snaplen(snaplen: int | None, maximum: int = MAX_SNAPLEN) -> int:
    """The snaplen minimega accepts per capture; its default for 0 or None."""

    if not snaplen:
        return DEFAULT_SNAPLEN

    if not MIN_SNAPLEN <= snaplen <= maximum:
        raise ValueError(
            f"snaplen {snaplen} is not from {MIN_SNAPLEN} to {maximum}, "
            "the range minimega accepts for one capture"
        )

    return snaplen


def _names(kind: str, values: Iterable[str], pattern: re.Pattern[str] = _NAME) -> str:
    out = []
    for value in values:
        if not pattern.fullmatch(value):
            raise AppError(f"invalid {kind} {value!r} in a minimega capture option")
        out.append(value)

    return ",".join(out)


def capture_options(
    *,
    filter: str | None = None,  # noqa: A002
    snaplen: int | None = None,
    format: str | None = None,  # noqa: A002
    vlans: Iterable[str] = (),
    vms: Iterable[str] = (),
    bridges: Iterable[str] = (),
    max_snaplen: int = MAX_SNAPLEN,
) -> str:
    """The `[option]...` text of a minimega 3.4.0 capture command.

    Every value is checked here, so nothing unsafe reaches the command line. The
    snaplen is always given, because minimega otherwise uses the namespace's.
    """

    options: list[str] = []

    if format:
        options.append(f"format={_names('format', [format])}")
    if vlans:
        options.append(f"vlans={_names('vlan', vlans, _VLAN_NAME)}")
    if bridges:
        options.append(f"bridges={_names('bridge', bridges)}")
    if vms:
        options.append(f"vms={_names('vm', vms)}")
    if filter:
        options.append(f"filter='{utils._validate_mm_filter(filter)}'")
    options.append(f"snaplen={check_snaplen(snaplen, max_snaplen)}")

    return " ".join(options)


def check_folder(folder: Path) -> None:
    """Raise when minimega would misread a capture file in this run folder, which
    has the name of the component. phenix does not limit that name."""

    if re.search(r"[\s'\"\\#$]", str(folder)):
        raise AppError(
            f"minimega cannot capture to {str(folder)!r}: the path has a space, a "
            "quote, or one of \\ # $; rename the component or the folder that has it"
        )


def rows(resps: Any) -> list[dict[str, str]]:
    """Rows of minimega table responses, keyed by their own header, with the node
    that answered as `host`.

    Never index a column by position: minimega adds columns between releases.
    """

    out: list[dict[str, str]] = []

    for resp in resps or []:
        if not isinstance(resp, dict):
            continue

        header = resp.get("Header") or []
        out.extend(
            {**dict(zip(header, row, strict=False)), "host": resp.get("Host", "")}
            for row in resp.get("Tabular") or []
        )

    return out


def latest(*listings: Iterable[dict[str, str]]) -> list[dict[str, str]]:
    """The last row of each capture file. A file that a later listing leaves out
    keeps its earlier row. The member rows of a namespace capture have no file."""

    found = {row["path"]: row for rows_ in listings for row in rows_ if row.get("path")}
    return list(found.values())


def local_host(mm: Any) -> str:
    """The node that mm is connected to. Only this node answers an echo."""

    return mm.echo("host")[0]["Host"]


def delete(mm: Any, ours: Iterable[dict[str, str]]) -> None:
    """Stop the listed VM and bridge captures, and no other capture on the same
    interface or bridge. minimega answers with no rows, so read them before."""

    local = ""
    for row in ours:
        local = local or local_host(mm)
        logger.info(f"stopping capture {row['id']} on {row['host']} to {row['path']}")

        # an ID belongs to one host, and minimega does not mesh send to itself
        if row["host"] == local:
            mm.capture_pcap_delete_id(row["id"])
        else:
            mm.mesh_send(row["host"], f"capture pcap delete id {row['id']}")


def delete_namespace(mm: Any, ours: Iterable[dict[str, str]]) -> list[dict[str, str]]:
    """Stop the listed namespace captures; return minimega's final rows."""

    final: list[dict[str, str]] = []
    for row in ours:
        logger.info(f"stopping namespace capture {row['id']} to {row['path']}")
        final.extend(rows(mm.capture_pcap_delete_namespace(row["id"])))

    return final


def path_of(row: dict[str, str]) -> Path | None:
    """The capture file of a listing row."""

    return Path(row["path"]) if row.get("path") else None


def is_under(row: dict[str, str], folder: Path) -> bool:
    """True when the row's capture file is in `folder` or below it."""

    path = path_of(row)
    return path is not None and path.is_relative_to(folder)


def is_vm(row: dict[str, str], vm: str, interface: int | str | None = None) -> bool:
    """True when the row is a capture of the VM (`all`: of any VM), on the
    interface if given."""

    # the row of a bridge capture has no interface, so its name is empty
    name, _, index = row.get("interface", "").rpartition(":")
    return (
        bool(name)
        and vm in (name, WILDCARD)
        and (interface is None or index == str(interface))
    )


def counter(value: str | None) -> int | str | None:
    """A counter column as an integer, or as it is when it is not one."""

    if value is None or value == "":
        return None

    try:
        return int(value)
    except ValueError:
        return value


def summarize(row: dict[str, str]) -> dict[str, Any]:
    """The state and counters of a listing row, for a status file."""

    summary: dict[str, Any] = {}

    for key in ("state", "packets", "kdrops"):
        if (value := counter(row.get(key))) is not None:
            summary[f"minimega_{key}"] = value

    return summary


def check_final(rows_: Iterable[dict[str, str]]) -> None:
    """Raise with minimega's error for each capture that failed.

    A capture that stopped because it was full or stalled only logs a warning, and
    so does a host that failed in a namespace capture: the others are in the file.
    """

    failed: list[str] = []

    for row in rows_:
        state = row.get("state", "")
        where = row.get("path") or f"id {row.get('id', '?')}"

        if row.get("member"):
            if state in FAILED_STATES | WARN_STATES:
                logger.warning(
                    f"minimega namespace capture {where} can miss frames of host "
                    f"{row['member']} bridge {row.get('bridge')}: {state}: "
                    f"{row.get('error') or 'no error given'}"
                )
        elif state in FAILED_STATES:
            failed.append(f"{where}: {state}: {row.get('error') or 'no error given'}")
        elif state in WARN_STATES:
            logger.warning(
                f"minimega capture {where} is {state}; its file may end early"
            )

    if failed:
        raise RuntimeError("minimega capture failed: " + "; ".join(failed))


def count_mirrors(output: str) -> int:
    """The number of rows in `ovs-vsctl get Bridge <br> mirrors` output."""

    text = output.strip()
    if not (text.startswith("[") and text.endswith("]")):
        raise ValueError(f"cannot read the Open vSwitch mirror list {output!r}")

    return len([m for m in text[1:-1].split(",") if m.strip()])
