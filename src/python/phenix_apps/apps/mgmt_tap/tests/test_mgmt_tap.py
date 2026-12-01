"""Unit tests for the mgmt_tap app."""

import pytest
from box import Box

from phenix_apps.apps import AppBase
from phenix_apps.apps.mgmt_tap.app import MgmtTap

pytestmark = pytest.mark.app_class(cls=MgmtTap, name="mgmt_tap")


def _configure(mock_app, metadata=None, spec=None):
    """Set the metadata / experiment spec that _get_bridge() reads."""
    mock_app.metadata = metadata if metadata is None else Box(metadata)
    mock_app.experiment = Box({"spec": spec or {}})
    return mock_app


# --- Bridge resolution -------------------------------------------------------


def test_metadata_bridge_takes_precedence(mock_app):
    """An explicit bridge in app metadata wins over the experiment default."""
    app = _configure(mock_app, {"bridge": "metabr"}, {"defaultBridge": "expbr"})
    assert app._get_bridge() == "metabr"


def test_falls_back_to_experiment_default_bridge(mock_app):
    """With no metadata bridge, the experiment's defaultBridge is used."""
    app = _configure(mock_app, {}, {"defaultBridge": "expbr"})
    assert app._get_bridge() == "expbr"


def test_falls_back_to_phenix_when_no_default_bridge(mock_app):
    """Neither metadata nor spec set a bridge, so the built-in default applies."""
    app = _configure(mock_app, {}, {})
    assert app._get_bridge() == MgmtTap.DEFAULT_BRIDGE == "phenix"


@pytest.mark.parametrize("empty", ["", None])
def test_empty_metadata_bridge_is_ignored(mock_app, empty):
    """A blank bridge value must not shadow the experiment default."""
    app = _configure(mock_app, {"bridge": empty}, {"defaultBridge": "expbr"})
    assert app._get_bridge() == "expbr"


def test_absent_metadata_is_tolerated(mock_app):
    """metadata may be None/empty; resolution must not raise."""
    app = _configure(mock_app, None, {"defaultBridge": "expbr"})
    assert app._get_bridge() == "expbr"


# --- Bridge is threaded into the minimega command ----------------------------


def test_post_start_uses_resolved_bridge(mock_app, mocker):
    """The resolved bridge is what actually lands in the `tap create` command."""
    app = _configure(mock_app, {"bridge": "metabr"}, {"defaultBridge": "expbr"})
    app.bridge = app._get_bridge()
    app.vlan = "MGMT"
    app.subnet = None
    app.tap = "testexp_test"
    app.hosts = ["host1"]
    app.experiment.status = Box({"vlans": {"MGMT": 101}})

    mocker.patch.object(MgmtTap, "_get_mm_connection", return_value=mocker.MagicMock())
    compute_cmd = mocker.patch("phenix_apps.apps.mgmt_tap.app.mm_compute_cmd")

    app.post_start()

    command = compute_cmd.call_args.kwargs["command"]
    assert "bridge metabr" in command
    assert "bridge phenix" not in command


# --- VLAN alias resolution ---------------------------------------------------


def _post_start_app(mock_app, vlan, vlans):
    mock_app.vlan = vlan
    mock_app.subnet = None
    mock_app.bridge = "phenix"
    mock_app.tap = "testexp_test"
    mock_app.hosts = ["host1"]
    mock_app.experiment = Box({"status": {"vlans": vlans}})
    return mock_app


@pytest.mark.parametrize("alias", ["mgmt", "MGMT", "Mgmt"])
def test_vlan_alias_matches_case_insensitively(mock_app, mocker, alias):
    """A topology that renames MGMT to mgmt must still resolve the VLAN."""
    app = _post_start_app(mock_app, alias, {"mgmt": 101})
    mocker.patch.object(MgmtTap, "_get_mm_connection", return_value=mocker.MagicMock())
    compute_cmd = mocker.patch("phenix_apps.apps.mgmt_tap.app.mm_compute_cmd")

    app.post_start()

    assert compute_cmd.call_args.kwargs["command"].startswith("create 101 ")


def test_missing_vlan_error_names_the_alias(mock_app):
    """The error message must contain the alias, not a literal '{self.vlan}'."""
    app = _post_start_app(mock_app, "MGMT_9", {"other": 5})

    with pytest.raises(RuntimeError, match="alias MGMT_9"):
        app.post_start()


# --- Tap name ------------------------------------------------------------------


def _init_app(mocker, metadata):
    """Run the real MgmtTap.__init__ with AppBase's stdin parsing stubbed out."""

    def base_init(self, name, stage, dryrun=False):
        self.name = name
        self.exp_name = "waterway-range"
        self.metadata = Box(metadata)
        self.experiment = Box({"spec": {}})

    mocker.patch.object(AppBase, "__init__", base_init)
    mocker.patch.object(MgmtTap, "_get_hosts", return_value=["host1"])
    return MgmtTap("mgmt_tap", "post-start")


@pytest.mark.parametrize(
    ("metadata", "tap"),
    [({"vlan": "OOB_NET"}, "waterway-_oob_"), ({}, "waterway-_mgmt")],
)
def test_tap_name_ends_with_the_vlan_alias(mocker, metadata, tap):
    """The tap is <experiment[:9]>_<vlan[:4]>, within minimega's 14 characters."""
    app = _init_app(mocker, metadata)
    assert app.tap == tap
    assert len(app.tap) <= 14
