"""Tests for the DNP3 master config FEPs and field device clients generate."""

from pathlib import Path

import pytest
from box import Box

from phenix_apps.apps.otsim.config import Config
from phenix_apps.apps.otsim.device import (
    DEFAULT_DOWNSTREAM,
    DOWNSTREAM_PROTOCOLS,
    FEP,
    FieldDeviceClient,
    FieldDeviceServer,
)
from phenix_apps.apps.otsim.protocols.protocol import SerialSettings
from phenix_apps.common.metadata import validate_metadata
from phenix_apps.testing.readme import readme_yaml


def node(hostname, metadata, address):
    return Box(
        {
            "general": {"hostname": hostname},
            "metadata": metadata,
            "topology": {
                "network": {"interfaces": [{"name": "IF0", "address": address}]}
            },
        }
    )


@pytest.fixture
def devices():
    rtu = FieldDeviceServer(
        node("rtu-1", {"dnp3": [{"type": "breaker", "name": "brkr-1"}]}, "10.0.0.1")
    )
    rtu.process({})
    return {"rtu-1": rtu}


def configure(device, devices):
    config = Config()
    config.init_xml_root()
    device.process(devices)
    device.configure(config, devices)
    return config.root.find("dnp3[@mode='client']/master")


@pytest.mark.parametrize("cls", [FEP, FieldDeviceClient])
def test_master_omits_scan_rate_when_unset(cls, devices):
    """Without a scan rate the element is left out so ot-sim applies its own
    default (issue #72)."""

    device = cls(node("fep-1", {"connected_rtus": ["rtu-1"]}, "10.0.0.2"))
    master = configure(device, devices)

    assert master is not None
    assert master.find("scan-rate") is None
    assert master.findall("input")


@pytest.mark.parametrize("cls", [FEP, FieldDeviceClient])
def test_master_uses_configured_scan_rate(cls, devices):
    device = cls(
        node("fep-1", {"connected_rtus": ["rtu-1"]}, "10.0.0.2"), {"scan-rate": 10}
    )
    master = configure(device, devices)

    assert master.findtext("scan-rate") == "10"


def chain(fep_md):
    """A Modbus field device behind a FEP, and a client behind the FEP."""

    rtu = FieldDeviceServer(
        node("rtu-1", {"modbus": [{"type": "breaker", "name": "brkr-1"}]}, "10.0.0.1")
    )
    rtu.process({})
    known = {"rtu-1": rtu}
    fep = FEP(node("fep-1", {"connected_rtus": ["rtu-1"], **fep_md}, "10.0.0.2"))
    fep.process(known)
    known["fep-1"] = fep

    client = FieldDeviceClient(node("scada", {"connected_rtus": ["fep-1"]}, "10.0.0.3"))
    config = Config()
    config.init_xml_root()
    client.process(known)
    client.configure(config, known)
    return config.root


def test_client_behind_fep_polls_its_default_dnp3_outstation():
    """The FEP serves DNP3 downstream by default, whatever it polls upstream."""

    root = chain({})

    assert root.findtext("dnp3[@mode='client']/endpoint") == "10.0.0.2:20000"
    assert root.find("dnp3[@mode='client']/master/input") is not None
    assert root.find("modbus[@mode='client']") is None


def test_client_behind_fep_follows_its_downstream_protocols():
    root = chain({"downstream": "modbus"})

    assert root.findtext("modbus[@mode='client']/endpoint") == "10.0.0.2:502"
    assert root.find("dnp3[@mode='client']") is None


def test_fep_behind_fep_polls_what_the_upstream_fep_serves():
    rtu = FieldDeviceServer(
        node("rtu-1", {"modbus": [{"type": "breaker", "name": "brkr-1"}]}, "10.0.0.1")
    )
    rtu.process({})
    known = {"rtu-1": rtu}
    known["fep-1"] = FEP(node("fep-1", {"connected_rtus": ["rtu-1"]}, "10.0.0.2"))
    fep2 = FEP(
        node("fep-2", {"upstream": ["fep-1"], "downstream": "modbus"}, "10.0.0.4")
    )
    config = Config()
    config.init_xml_root()
    fep2.process(known)
    fep2.configure(config, known)

    assert config.root.findtext("dnp3[@mode='client']/endpoint") == "10.0.0.2:20000"
    assert config.root.find("modbus[@mode='client']") is None
    assert config.root.findtext("modbus[@mode='server']/endpoint") == "10.0.0.4:502"


@pytest.mark.parametrize(
    ("downstream", "expected"),
    [
        ([], list(DEFAULT_DOWNSTREAM)),
        (["modbus", "dnp3"], list(DOWNSTREAM_PROTOCOLS)),
        (["modbus", "iec104"], ["modbus"]),
    ],
)
def test_fep_downstream_picks_from_the_shared_protocol_list(downstream, expected):
    fep = FEP(node("fep-1", {"downstream": downstream}, "10.0.0.2"))
    assert fep.downstream() == expected


SERIAL_IED = {
    "dnp3": {
        "serial": {
            "device": "/dev/ttySER0",
            "client-device": "/dev/ttySER1",
            "baud-rate": 9600,
            "parity": "even",
        },
        "devices": [{"type": "breaker", "name": "brkr-1"}],
    }
}


def serial_chain(ied_md):
    """A field device with `ied_md` polled by a FEP; returns both configs."""

    ied = FieldDeviceServer(node("ied-1", ied_md, "10.0.0.1"))
    ied.process({})
    known = {"ied-1": ied}
    fep = FEP(node("rtu-1", {"upstream": ["ied-1"]}, "10.0.0.2"))
    fep.process(known)

    roots = []
    for device, args in ((ied, ()), (fep, (known,))):
        config = Config()
        config.init_xml_root()
        device.configure(config, *args)
        roots.append(config.root)
    return roots


def serial_settings(elem):
    return {child.tag: child.text for child in elem.find("serial")}


def test_serial_dnp3_server_and_the_fep_polling_it_share_the_line():
    ied, fep = serial_chain(SERIAL_IED)
    line = {
        "baud-rate": "9600",
        "data-bits": "8",
        "stop-bits": "One",
        "parity": "Even",
    }

    server = ied.find("dnp3[@mode='server']")
    assert server.find("endpoint") is None
    assert serial_settings(server) == {"device": "/dev/ttySER0", **line}

    client = fep.find("dnp3[@mode='client']")
    assert client.find("endpoint") is None
    assert serial_settings(client) == {"device": "/dev/ttySER1", **line}
    assert client.find("master/input") is not None

    # the FEP's own downstream outstation stays on TCP
    assert fep.findtext("dnp3[@mode='server']/endpoint") == "10.0.0.2:20000"


def test_serial_modbus_client_defaults_to_the_server_device():
    _, fep = serial_chain(
        {
            "modbus": {
                "serial": {"device": "/dev/ttyS1", "stop-bits": 2},
                "devices": [{"type": "breaker", "name": "brkr-1"}],
            }
        }
    )

    assert serial_settings(fep.find("modbus[@mode='client']")) == {
        "device": "/dev/ttyS1",
        "baud-rate": "115200",
        "data-bits": "8",
        "stop-bits": "2",
        "parity": "None",
    }


@pytest.mark.parametrize(
    ("dnp3", "error"),
    [
        (
            {"interface": "IF0", "serial": {"device": "/dev/ttyS0"}},
            "sets both dnp3.interface and dnp3.serial",
        ),
        ({"serial": {"baud-rate": 9600}}, "\n  device: Field required"),
        (
            {"serial": {"device": "/dev/ttyS0", "baud-rate": "9600"}},
            "baud-rate: Input should be a valid integer",
        ),
        ({"serial": {"device": "/dev/tty S0"}}, "device: String should match"),
        (
            {"serial": {"device": "/dev/ttyS0", "parity": "mark"}},
            "parity: Input should be 'none', 'even' or 'odd'",
        ),
    ],
)
def test_invalid_serial_settings_name_the_host_and_field(dnp3, error):
    md = {"dnp3": {**dnp3, "devices": [{"type": "breaker", "name": "brkr-1"}]}}

    with pytest.raises(ValueError, match="ied-1") as ex:
        serial_chain(md)
    assert error in str(ex.value)


def test_serial_typo_hint_names_the_metadata_key():
    _, warnings = validate_metadata(
        SerialSettings, {"device": "/dev/ttyS0", "baudrate": 9600}, "ied-1"
    )

    assert warnings == [
        "baudrate: unknown key, ignored. Fix: remove it (did you mean 'baud-rate'?)"
    ]


def test_readme_serial_example():
    (example,) = readme_yaml(Path(__file__).parents[1] / "README.md", "Serial example")
    ied_md, rtu_md = (host["metadata"] for host in example["hosts"])
    ied = FieldDeviceServer(node("ied", ied_md, "10.0.0.1"))
    ied.process({})
    known = {"ied": ied}
    rtu = FEP(node("rtu", rtu_md, "10.0.0.2"))
    rtu.process(known)
    config = Config()
    config.init_xml_root()
    rtu.configure(config, known)

    client = config.root.find("dnp3[@mode='client']")
    assert serial_settings(client)["device"] == "/dev/ttySER0"
    assert serial_settings(client)["baud-rate"] == "9600"
    assert config.root.findtext("dnp3[@mode='server']/endpoint") == "10.0.0.2:20000"
