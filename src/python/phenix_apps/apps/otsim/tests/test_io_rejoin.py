"""Tests for the optional reconnectable and reentrant elements of the I/O module config."""

import lxml.etree as ET
import pytest
from box import Box

from phenix_apps.apps.otsim.app import OTSim

pytestmark = pytest.mark.app_class(
    cls=OTSim,
    name="ot-sim",
    stage="pre-start",
    real_methods=["extract_node", "extract_nodes_type"],
)


@pytest.fixture
def run(mock_app, tmp_path):
    def run(app=None, host=None):
        """Return the <io> element written for a device, given helics settings."""
        mock_app.metadata = Box({"helics": {"broker": {"address": "10.0.0.250"}}})
        mock_app.metadata.helics.update(app or {})

        metadata = {
            "type": "fd-server",
            "dnp3": [{"type": "breaker", "name": "brkr-1"}],
        }

        if host is not None:
            metadata["helics"] = host

        mock_app.app = Box({"hosts": [{"hostname": "rtu-1", "metadata": metadata}]})
        mock_app.experiment.spec.topology.nodes = [
            {
                "general": {"hostname": "rtu-1"},
                "network": {"interfaces": [{"name": "IF0", "address": "10.0.0.1"}]},
            }
        ]
        mock_app.otsim_dir = tmp_path / "configs"
        mock_app.otsim_dir.mkdir()
        mock_app._OTSim__init_defaults()

        mock_app.pre_start()

        root = ET.parse(mock_app.otsim_dir / "rtu-1.xml").getroot()
        io = root.find("io")

        assert io is not None

        return io

    return run


def options(io):
    return {el.tag: el.text for el in io if el.tag in ("reconnectable", "reentrant")}


def test_default_writes_neither_element(run):
    io = run()

    assert options(io) == {}
    # what was written before is still there
    assert io.findtext("broker-endpoint") == "10.0.0.250"
    assert io.findtext("federate-name") == "rtu-1"


def test_false_writes_neither_element(run):
    assert options(run({"reconnectable": False, "reentrant": False})) == {}


@pytest.mark.parametrize("option", ["reconnectable", "reentrant"])
def test_app_setting_writes_only_its_element(run, option):
    assert options(run({option: True})) == {option: "true"}


def test_host_setting_is_enough(run):
    io = run(host={"reconnectable": True, "reentrant": True})

    assert options(io) == {"reconnectable": "true", "reentrant": "true"}


def test_host_setting_wins_over_the_app_setting(run):
    io = run({"reconnectable": True, "reentrant": True}, host={"reentrant": False})

    assert options(io) == {"reconnectable": "true"}


@pytest.mark.parametrize(
    ("value", "written"),
    [("on", True), ("Off", False), (1, True), (0, False)],
)
def test_string_values_are_read_as_flags(run, value, written):
    io = run({"reconnectable": value})

    assert options(io) == ({"reconnectable": "true"} if written else {})


def test_null_host_setting_falls_back_to_the_app_setting(run):
    io = run({"reconnectable": True}, host={"reconnectable": None})

    assert options(io) == {"reconnectable": "true"}
