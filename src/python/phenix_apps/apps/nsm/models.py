"""Metadata models for the nsm app."""

from typing import Annotated

from pydantic import Field, model_validator

from phenix_apps.common.metadata import Interface, MetadataBlock

# Malcolm's admin account; the image checks the same pattern.
Username = Annotated[str, Field(pattern=r"^[A-Za-z][A-Za-z0-9._-]{0,31}$")]
# One line of printable ASCII: the image reads it with sed and hashes it with openssl.
Password = Annotated[str, Field(min_length=8, max_length=127, pattern=r"^[ -~]+$")]
# A parseus integration (gpib, winlog, zeek, ...); the image checks [a-z,].
Integration = Annotated[str, Field(pattern=r"^[a-z]+$")]
# Malcolm's web UI has 443 on the same VM.
Port = Annotated[int, Field(ge=1, le=65535)]
MALCOLM_PORT = 443


class MalcolmSpec(MetadataBlock):
    admin_user: Username = "admin"
    # Unset: the image picks a random one and keeps it in /root/malcolm-admin-password.
    admin_password: Password | None = None
    # Malcolm's Zeek loads CISA's ICSNPP parsers (Modbus, DNP3, EtherNet/IP, S7comm, ...).
    ics: bool = True
    # With ics: Zeek also labels ICS protocols it has no parser for by their ports.
    ics_best_guess: bool = True


class ParseusSpec(MetadataBlock):
    integrations: list[Integration] = Field(default_factory=lambda: ["zeek"])
    # Serve the web UI on the VM's address (ui_interface, else its first static
    # address off the capture interface) instead of 127.0.0.1 only.
    expose_ui: bool = True
    # The web UI's ports; the image's defaults, off Malcolm's 443.
    http_port: Port = 8080
    https_port: Port = 8443

    @model_validator(mode="after")
    def _check(self) -> "ParseusSpec":
        if len(set(self.integrations)) != len(self.integrations):
            raise ValueError("integrations lists one twice")
        if MALCOLM_PORT in (self.http_port, self.https_port):
            raise ValueError(f"port {MALCOLM_PORT} is Malcolm's web UI")
        if self.http_port == self.https_port:
            raise ValueError("http_port and https_port are the same")
        return self


class NsmMetadata(MetadataBlock):
    malcolm: MalcolmSpec = MalcolmSpec()
    parseus: ParseusSpec = ParseusSpec()


class HostSpec(MetadataBlock):
    """A hosts entry's metadata: one kali-purple VM, which runs Malcolm and parseus."""

    # The topology interface to sniff (a mirror or tap port). Unset: the image
    # picks the first interface with no IPv4 address, else the default route's.
    capture_interface: Interface | None = None
    # The interface whose address serves parseus's web UI.
    ui_interface: Interface | None = None
    # Override the app-level block for this host.
    malcolm: MalcolmSpec | None = None
    parseus: ParseusSpec | None = None

    @model_validator(mode="after")
    def _interfaces(self) -> "HostSpec":
        if self.capture_interface and self.capture_interface == self.ui_interface:
            raise ValueError("ui_interface is the capture interface")
        return self
