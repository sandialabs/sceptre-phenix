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
