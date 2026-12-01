"""Broker lookup failures keep their role context."""

import subprocess
from types import SimpleNamespace

import pytest

from phenix_apps.apps.helics.app import Helics


def make_app(broker_md, federates=()):
    app = object.__new__(Helics)
    app.name = "helics"
    app.metadata = {"broker": broker_md}

    def extract_node_ip(host, iface):
        if host == "missinghost":
            raise ValueError(f"node {host} not found")
        return "10.0.0.1"

    app.extract_node_ip = extract_node_ip
    app.extract_node_hostname_for_ip = lambda ip: "root"
    app.is_booting = lambda host: True
    app.add_label = lambda *a, **k: None
    app.add_inject = lambda *a, **k: None
    app.extract_annotated_topology_nodes = lambda key: list(federates)
    return app


def test_root_broker_not_found():
    app = make_app({"root": "missinghost|eth0"})
    with pytest.raises(ValueError, match="root broker not found in topology"):
        app.pre_start()


def test_sub_broker_not_found(tmp_path):
    fed = SimpleNamespace(
        general=SimpleNamespace(hostname="fed1"),
        annotations={"helics/federate": [{"broker": "missinghost|eth0"}]},
    )
    app = make_app({"root": "10.0.0.1"}, [fed])
    app.helics_dir = tmp_path
    with pytest.raises(ValueError, match=r"^broker not found in topology"):
        app.pre_start()


def test_federates_wait_for_the_root_broker_port(tmp_path):
    sub_broker_app(tmp_path, []).pre_start()

    script = tmp_path / "wait-broker.sh"
    text = script.read_text()
    assert 'timeout 1 bash -c "exec 3<> /dev/tcp/10.0.0.1/23404"' in text
    assert "ping" not in text
    subprocess.run(["bash", "-n", str(script)], check=True)


def sub_broker_app(tmp_path, brokers):
    """A root on 10.0.0.1 and one federate node per annotation broker in `brokers`."""

    feds = [
        SimpleNamespace(
            general=SimpleNamespace(hostname=f"fed{i}"),
            annotations={"helics/federate": [{"broker": broker, "fed-count": 1}]},
        )
        for i, broker in enumerate(brokers)
    ]
    app = make_app({"root": "10.0.0.1"}, feds)
    app.helics_dir = tmp_path
    ips = {"root": "10.0.0.1", "sub": "10.0.0.2"}
    app.extract_node_ip = lambda host, iface: ips[host]
    app.extract_node_hostname_for_ip = lambda ip: {v: k for k, v in ips.items()}.get(
        ip.split(":")[0]
    )
    return app


@pytest.mark.parametrize(
    "broker",
    ["10.0.0.2", "sub|IF0", "10.0.0.2:24000"],
    ids=["ip", "host-iface", "ip-port"],
)
def test_sub_broker_from_each_annotation_form(tmp_path, broker):
    """The README's forms: an address without a port, hostname|iface, or ip:port."""

    sub_broker_app(tmp_path, [broker]).pre_start()

    script = (tmp_path / "sub-broker.sh").read_text()
    assert "--broker 10.0.0.1 --local_interface 10.0.0.2:24000" in script
    assert "-f1 " in script
    assert "--subbrokers 1 " in (tmp_path / "root-broker.sh").read_text()


def test_sub_broker_counts_every_federate_in_any_form(tmp_path):
    sub_broker_app(tmp_path, ["10.0.0.2", "sub|IF0", "10.0.0.2:24000"]).pre_start()

    script = (tmp_path / "sub-broker.sh").read_text()
    assert script.count("--name ") == 1
    assert "-f3 " in script


def test_two_sub_broker_endpoints_on_one_host(tmp_path):
    sub_broker_app(tmp_path, ["10.0.0.2:24000", "10.0.0.2:24001"]).pre_start()

    script = (tmp_path / "sub-broker.sh").read_text()
    assert script.count("--name ") == 2
    assert "--local_interface 10.0.0.2:24001" in script
    assert "--subbrokers 2 " in (tmp_path / "root-broker.sh").read_text()


@pytest.mark.parametrize(
    ("brokers", "subbrokers"),
    [([], None), (["10.0.0.2"], "--subbrokers 1 ")],
    ids=["flat", "hierarchical"],
)
def test_root_broker_always_serves_the_web_api(tmp_path, brokers, subbrokers):
    sub_broker_app(tmp_path, brokers).pre_start()

    script = (tmp_path / "root-broker.sh").read_text()
    assert '--web --http_server_args="--http_port=8080 --external"' in script
    assert ("--subbrokers" in script) == bool(subbrokers)
    if subbrokers:
        assert subbrokers in script


def test_broker_flags(tmp_path):
    app = sub_broker_app(tmp_path, ["10.0.0.2"])
    app.metadata["broker"].update(
        {"dynamic": True, "disconnect-on-lost-connection": "false"}
    )
    app.pre_start()

    for name in ("root", "sub"):
        script = (tmp_path / f"{name}-broker.sh").read_text()
        assert "--dynamic" in script
        assert "disconnect_on_lost_connection" not in script


def test_broker_flags_default(tmp_path):
    sub_broker_app(tmp_path, ["10.0.0.2"]).pre_start()

    script = (tmp_path / "sub-broker.sh").read_text()
    assert "--dynamic" not in script
    assert "grep -q -e --disconnect_on_lost_connection" in script
