"""Unit tests for the stage dispatch of AppBase."""

import io
import json
import sys

import pytest

from phenix_apps.apps import AppBase


class Launcher(AppBase):
    def post_launch(self) -> None:
        self.experiment.status.apps = {"launcher": "launched"}


@pytest.mark.parametrize(
    ("stage", "want"),
    [("post-launch", {"launcher": "launched"}), ("not-a-stage-yet", None)],
)
def test_stage(monkeypatch, capsys, tmp_path, stage, want):
    """post-launch runs post_launch; a stage AppBase does not know passes through."""
    experiment = {
        "metadata": {"name": "exp"},
        "spec": {
            "experimentName": "exp",
            "baseDir": str(tmp_path),
            "scenario": {"apps": [{"name": "launcher"}]},
        },
        "status": {},
    }
    monkeypatch.setattr(sys, "argv", ["phenix-app-launcher", stage])
    monkeypatch.setattr(sys, "stdin", io.StringIO(json.dumps(experiment)))

    Launcher.main("launcher")

    assert json.loads(capsys.readouterr().out)["status"].get("apps") == want


class Recorder(AppBase):
    """Records in the experiment which stage method ran."""

    def _record(self, method: str) -> None:
        self.experiment.status.apps = {"recorder": method}

    def configure(self) -> None:
        self._record("configure")

    def pre_start(self) -> None:
        self._record("pre_start")

    def post_launch(self) -> None:
        self._record("post_launch")

    def post_start(self) -> None:
        self._record("post_start")

    def running(self) -> None:
        self._record("running")

    def cleanup(self) -> None:
        self._record("cleanup")


@pytest.fixture
def run_stage(monkeypatch, tmp_path):
    """Return a function that runs a stage as phenix does: JSON on stdin."""
    experiment = {
        "metadata": {"name": "exp"},
        "spec": {
            "experimentName": "exp",
            "baseDir": str(tmp_path),
            "scenario": {"apps": [{"name": "recorder"}]},
        },
        "status": {},
    }
    # it replaces the handlers of the global logger
    monkeypatch.setattr("phenix_apps.apps.configure_logging", lambda **_: None)

    def run(stage):
        monkeypatch.setattr(sys, "argv", ["phenix-app-recorder", stage])
        monkeypatch.setattr(sys, "stdin", io.StringIO(json.dumps(experiment)))
        Recorder.main("recorder")

    return run


@pytest.mark.parametrize("stage", AppBase.valid_stages)
def test_main_runs_the_method_of_each_valid_stage(run_stage, capsys, stage):
    run_stage(stage)

    apps = json.loads(capsys.readouterr().out)["status"].get("apps")
    assert apps == {"recorder": stage.replace("-", "_")}


def test_main_exits_with_1_and_no_output_when_the_stage_fails(
    run_stage, capsys, mocker
):
    mocker.patch.object(Recorder, "configure", side_effect=RuntimeError("failed"))

    with pytest.raises(SystemExit) as exited:
        run_stage("configure")

    assert exited.value.code == 1
    assert capsys.readouterr().out == ""
