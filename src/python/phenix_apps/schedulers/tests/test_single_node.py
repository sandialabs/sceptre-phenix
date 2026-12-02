"""Unit tests for the single-node scheduler."""

import io
import json

from phenix_apps.schedulers.single_node.scheduler import SingleNode


def test_each_unscheduled_vm_goes_to_the_first_host(monkeypatch, capsys):
    experiment = {
        "spec": {
            "topology": {
                "nodes": [
                    {"general": {"hostname": name}} for name in ("vm1", "vm2", "vm3")
                ]
            },
            "schedules": {"vm2": "beta"},
        },
        "hosts": [{"name": "alpha"}, {"name": "beta"}],
    }
    monkeypatch.setattr("sys.argv", ["phenix-scheduler-single-node"])
    monkeypatch.setattr("sys.stdin", io.StringIO(json.dumps(experiment)))

    SingleNode()

    schedules = json.loads(capsys.readouterr().out)["spec"]["schedules"]
    assert schedules == {"vm1": "alpha", "vm2": "beta", "vm3": "alpha"}
