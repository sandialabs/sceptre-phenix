import ipaddress
from collections.abc import Callable
from typing import Literal

import lxml.etree as ET
from pydantic import Field, PositiveInt

from phenix_apps.common import utils
from phenix_apps.common.metadata import FilePath, MetadataBlock, parse_metadata


class SerialSettings(MetadataBlock):
    """`<protocol>.serial` host metadata: the server on this host uses a serial
    port instead of a TCP endpoint, and every client polling it does too."""

    device: FilePath
    # the port a client polling this host opens; defaults to `device`
    client_device: FilePath | None = Field(None, alias="client-device")
    baud_rate: PositiveInt = Field(115200, alias="baud-rate")
    data_bits: Literal[5, 6, 7, 8] = Field(8, alias="data-bits")
    stop_bits: Literal[1, 2] = Field(1, alias="stop-bits")
    parity: Literal["none", "even", "odd"] = "none"


class Protocol:
    def __init__(self, name):
        self.name = name

    def init_xml_root(self, mode, node, name):
        raise NotImplementedError(
            f"init_xml_root not implemented for {self.name} protocol"
        )

    def registers_to_xml(self, infra, devices):
        raise NotImplementedError(
            f"registers_to_xml not implemented for {self.name} protocol"
        )


def _hostname(node) -> str:
    return node.get("hostname") or node.get("general", {}).get("hostname", "?")


def resolve_serial(node, protocol: str) -> SerialSettings | None:
    """The host's `<protocol>.serial` settings, or None when it uses TCP."""
    settings = node.metadata.get(protocol)
    if not isinstance(settings, dict) or "serial" not in settings:
        return None

    if "interface" in settings:
        raise ValueError(
            f"'{_hostname(node)}' sets both {protocol}.interface and "
            f"{protocol}.serial; a {protocol} server uses one or the other"
        )
    return parse_metadata(
        SerialSettings,
        settings["serial"],
        _hostname(node),
        f"ot-sim {protocol}.serial on host",
    )


def add_transport(
    root,
    mode: str,
    node,
    protocol: str,
    default_port: int,
    stop_bits: Callable[[int], str],
) -> None:
    """Add the `<endpoint>` or `<serial>` element that `node`'s server (and a
    client polling it) uses. ot-sim initializes a channel for each of the two it
    finds, so exactly one is written."""
    serial = resolve_serial(node, protocol)
    if serial is None:
        ip, port = resolve_endpoint(node, protocol, default_port)
        ET.SubElement(root, "endpoint").text = f"{ip}:{port}"
        return

    device = serial.device
    if mode == "client" and serial.client_device:
        device = serial.client_device

    elem = ET.SubElement(root, "serial")
    ET.SubElement(elem, "device").text = device
    ET.SubElement(elem, "baud-rate").text = str(serial.baud_rate)
    ET.SubElement(elem, "data-bits").text = str(serial.data_bits)
    ET.SubElement(elem, "stop-bits").text = stop_bits(serial.stop_bits)
    ET.SubElement(elem, "parity").text = serial.parity.capitalize()


def resolve_endpoint(node, protocol: str, default_port: int) -> tuple[str, int]:
    """Listen address for a protocol server on `node`.

    `<protocol>.interface` in the host metadata may be `ip[:port]` or
    `iface[:port]`; otherwise the first topology interface is used.
    """
    settings = node.metadata.get(protocol)
    interfaces = node.topology.network.interfaces
    ip = None
    port = default_port

    if isinstance(settings, dict) and "interface" in settings:
        try:
            addr, given = utils.split_host_port(str(settings["interface"]))
        except ValueError as ex:
            raise ValueError(
                f"'{node.hostname}' has an invalid {protocol} interface: {ex}"
            ) from None
        port = given or default_port
        try:
            ip = str(ipaddress.ip_address(addr))
        except ValueError:
            # assume an interface name was provided
            for i in interfaces:
                if i["name"] == addr and "address" in i:
                    ip = i["address"]
                    break
    elif interfaces and "address" in interfaces[0]:
        ip = interfaces[0]["address"]

    if not ip:
        raise ValueError(
            f"'{node.hostname}' has no addressed interface for its {protocol} endpoint"
        )
    return ip, port
