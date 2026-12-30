import io
import json
import stat
from pathlib import Path

import pytest

from phenix_apps.apps.nsm.app import NSM_ENV, HostPlan, Nsm
from phenix_apps.apps.nsm.models import HostSpec, NsmMetadata
from phenix_apps.common.error import AppError
from phenix_apps.common.metadata import validate_metadata

PASSWORD = "Tr0ub4dor&3!!"


def iface(name, address=None, proto="static"):
    entry = {"name": name, "vlan": "EXP", "proto": proto}
    if address:
        entry |= {"address": address, "mask": 24}
    return entry


def node(hostname, *interfaces, os_type="linux", **extra):
    return {
        "general": {"hostname": hostname},
        "hardware": {"os_type": os_type, "drives": [{"image": f"{hostname}.qc2"}]},
        "network": {"interfaces": list(interfaces)},
        **extra,
    }


NODES = [
    node("watch", iface("mgmt", "10.0.0.5"), iface("mirror", proto="manual")),
    node("purple", iface("eth0", "10.0.0.6"), iface("span", proto="manual")),
]
HOSTS = [
    {
        "hostname": "watch",
        "metadata": {"capture_interface": "mirror"},
    },
    {
        "hostname": "purple",
        "metadata": {"capture_interface": "span"},
    },
]


def make_app(
    monkeypatch, tmp_path, metadata=None, hosts=HOSTS, nodes=NODES, mirror=None
):
    apps = [{"name": "nsm", "metadata": metadata or {}, "hosts": hosts}]
    if mirror:
        hosts = [
            {"hostname": h, "metadata": {"interface": i, "vlans": ["EXP"]}}
            for h, i in mirror.items()
        ]
        apps.append({"name": "mirror", "metadata": {"version": "v1"}, "hosts": hosts})
    spec = {
        "experimentName": "watchtower",
        "baseDir": str(tmp_path),
        "topology": {"nodes": nodes},
        "scenario": {"apps": apps},
    }
    monkeypatch.setattr("sys.stdin", io.StringIO(json.dumps({"spec": spec})))
    return Nsm("nsm", "pre-start")


def envs(app):
    return {plan.hostname: plan.env for plan in app.plan()}


PORTS = {"PARSEUS_HTTP_PORT": "8080", "PARSEUS_HTTPS_PORT": "8443"}
ICS = {"MALCOLM_ICS": "true", "MALCOLM_ICS_BEST_GUESS": "true"}


def test_default_plan(monkeypatch, tmp_path):
    assert envs(make_app(monkeypatch, tmp_path)) == {
        "watch": {
            "NSM_CAPTURE_INDEX": "2",
            "MALCOLM_ADMIN_USER": "admin",
            **ICS,
            "PARSEUS_INTEGRATIONS": "zeek",
            **PORTS,
            "PARSEUS_ADDRESS": "10.0.0.5",
        },
        "purple": {
            "NSM_CAPTURE_INDEX": "2",
            "MALCOLM_ADMIN_USER": "admin",
            **ICS,
            "PARSEUS_INTEGRATIONS": "zeek",
            **PORTS,
            "PARSEUS_ADDRESS": "10.0.0.6",
        },
    }


def test_app_level_settings_and_host_overrides(monkeypatch, tmp_path):
    metadata = {
        "malcolm": {"admin_user": "analyst", "admin_password": PASSWORD},
        "parseus": {
            "integrations": ["gpib", "zeek"],
            "expose_ui": False,
            "https_port": 9443,
        },
    }
    hosts = [
        HOSTS[0],
        {
            "hostname": "purple",
            "metadata": {"parseus": {"integrations": []}, "malcolm": {}},
        },
    ]
    assert envs(make_app(monkeypatch, tmp_path, metadata, hosts)) == {
        "watch": {
            "NSM_CAPTURE_INDEX": "2",
            "MALCOLM_ADMIN_USER": "analyst",
            "MALCOLM_ADMIN_PASSWORD": PASSWORD,
            **ICS,
            "PARSEUS_INTEGRATIONS": "gpib,zeek",
            "PARSEUS_HTTP_PORT": "8080",
            "PARSEUS_HTTPS_PORT": "9443",
        },
        # a host block replaces the app block whole: expose_ui and the ports are
        # back to their defaults, an empty list turns Zeek off, and the admin
        # login is the default one with a random password
        "purple": {
            "MALCOLM_ADMIN_USER": "admin",
            **ICS,
            "PARSEUS_INTEGRATIONS": "",
            **PORTS,
            "PARSEUS_ADDRESS": "10.0.0.6",
        },
    }


def test_ics_parsers_can_be_turned_off(monkeypatch, tmp_path):
    metadata = {"malcolm": {"ics": False}}
    hosts = [
        HOSTS[0],
        {"hostname": "purple", "metadata": {"malcolm": {"ics_best_guess": False}}},
    ]
    plans = envs(make_app(monkeypatch, tmp_path, metadata, hosts))
    assert plans["watch"]["MALCOLM_ICS"] == "false"
    # a host block replaces the app block: ics is back to its default here
    assert plans["purple"]["MALCOLM_ICS"] == "true"
    assert plans["purple"]["MALCOLM_ICS_BEST_GUESS"] == "false"


def test_ui_address_choice(monkeypatch, tmp_path):
    nodes = [
        node(
            "purple",
            iface("tap", proto="manual"),
            iface("dyn", proto="dhcp"),
            iface("lan", "192.168.1.9"),
            iface("mgmt", "172.16.0.9"),
        )
    ]

    def address(metadata, top=None):
        hosts = [{"hostname": "purple", "metadata": {**metadata}}]
        app = make_app(monkeypatch, tmp_path, top, hosts, nodes)
        return envs(app)["purple"].get("PARSEUS_ADDRESS")

    assert address({}) == "192.168.1.9"
    assert address({"capture_interface": "lan"}) == "172.16.0.9"
    assert address({"ui_interface": "mgmt"}) == "172.16.0.9"
    assert address({}, {"parseus": {"expose_ui": False}}) is None
    # ui_interface wins over expose_ui false
    assert (
        address({"ui_interface": "lan"}, {"parseus": {"expose_ui": False}})
        == "192.168.1.9"
    )


@pytest.mark.parametrize(
    "ui",
    [
        iface("ui", "10.0.0.7", proto="dhcp"),
        iface("ui", "10.0.0.7", proto="manual"),
        {**iface("ui", "10.0.0.7"), "qinq": True},
    ],
)
def test_ui_address_needs_an_address_phenix_sets(monkeypatch, tmp_path, ui):
    # phenix's startup script sets no address on these, so skip them or refuse them
    nodes = [node("purple", ui, iface("lan", "192.168.1.9"))]
    hosts = [{"hostname": "purple", "metadata": {}}]
    app = make_app(monkeypatch, tmp_path, hosts=hosts, nodes=nodes)
    assert envs(app)["purple"]["PARSEUS_ADDRESS"] == "192.168.1.9"

    hosts = [{"hostname": "purple", "metadata": {"ui_interface": "ui"}}]
    app = make_app(monkeypatch, tmp_path, hosts=hosts, nodes=nodes)
    with pytest.raises(AppError, match="ui_interface 'ui' has no static address"):
        app.plan()


def test_no_address_warns_and_stays_local(monkeypatch, tmp_path):
    nodes = [node("purple", iface("tap", proto="manual"))]
    hosts = [{"hostname": "purple", "metadata": {}}]
    env = envs(make_app(monkeypatch, tmp_path, hosts=hosts, nodes=nodes))["purple"]
    assert "PARSEUS_ADDRESS" not in env
    assert "NSM_CAPTURE_INDEX" not in env


def test_capture_interface_from_the_mirror_app(monkeypatch, tmp_path):
    bare = [{"hostname": h, "metadata": {}} for h in ("watch", "purple")]
    nodes = [
        *NODES[:1],
        node("purple", iface("span", proto="manual"), iface("eth0", "10.0.0.6")),
    ]
    mirror = {"watch": "mirror", "purple": "span"}
    found = envs(
        make_app(monkeypatch, tmp_path, hosts=bare, nodes=nodes, mirror=mirror)
    )
    assert found["watch"]["NSM_CAPTURE_INDEX"] == "2"
    assert found["purple"]["NSM_CAPTURE_INDEX"] == "1"
    assert found["purple"]["PARSEUS_ADDRESS"] == "10.0.0.6"

    # capture_interface wins over the mirror app
    hosts = [
        {
            "hostname": "watch",
            "metadata": {"capture_interface": "mgmt"},
        }
    ]
    found = envs(make_app(monkeypatch, tmp_path, hosts=hosts, mirror=mirror))
    assert found["watch"]["NSM_CAPTURE_INDEX"] == "1"

    # the mirror app's port cannot also serve the UI
    hosts = [{"hostname": "purple", "metadata": {"ui_interface": "span"}}]
    app = make_app(monkeypatch, tmp_path, hosts=hosts, nodes=nodes, mirror=mirror)
    with pytest.raises(AppError, match="'span' is its capture interface"):
        app.plan()


def test_pre_start_injects_a_private_env_file(monkeypatch, tmp_path):
    app = make_app(monkeypatch, tmp_path, {"malcolm": {"admin_password": PASSWORD}})
    app.pre_start()

    for hostname in ("watch", "purple"):
        path = Path(tmp_path) / "nsm" / f"{hostname}.env"
        assert stat.S_IMODE(path.stat().st_mode) == 0o600
        injects = app.require_node(hostname).injections
        assert [(i.src, i.dst, i.permissions) for i in injects] == [
            (str(path), NSM_ENV, "0600")
        ]

    text = (Path(tmp_path) / "nsm" / "watch.env").read_text()
    assert text == (
        "NSM_CAPTURE_INDEX=2\n"
        "MALCOLM_ADMIN_USER=admin\n"
        f"MALCOLM_ADMIN_PASSWORD={PASSWORD}\n"
        "MALCOLM_ICS=true\n"
        "MALCOLM_ICS_BEST_GUESS=true\n"
        "PARSEUS_INTEGRATIONS=zeek\n"
        "PARSEUS_HTTP_PORT=8080\n"
        "PARSEUS_HTTPS_PORT=8443\n"
        "PARSEUS_ADDRESS=10.0.0.5\n"
    )

    # a restarted experiment does not inject twice
    app.pre_start()
    assert len(app.require_node("watch").injections) == 1


def test_no_hosts_is_a_no_op(monkeypatch, tmp_path):
    app = make_app(monkeypatch, tmp_path, hosts=None)
    app.pre_start()
    assert not (Path(tmp_path) / "nsm").exists()


@pytest.mark.parametrize(
    ("hosts", "nodes", "problem"),
    [
        (
            [{"hostname": "ghost", "metadata": {}}],
            NODES,
            "not in the topology",
        ),
        ([HOSTS[0], HOSTS[0]], NODES, "listed twice"),
        (
            [
                {
                    "hostname": "watch",
                    "metadata": {"capture_interface": "eth9"},
                }
            ],
            NODES,
            "no interface 'eth9' \\(it has: mgmt, mirror\\)",
        ),
        (
            [
                {
                    "hostname": "purple",
                    "metadata": {"ui_interface": "span"},
                }
            ],
            NODES,
            "has no static address",
        ),
        ([HOSTS[0]], [node("watch", os_type="windows")], "not Linux"),
        ([HOSTS[0]], [node("watch", external=True)], "external"),
        (
            [HOSTS[0]],
            [node("watch", labels={"disable-injects": "true"})],
            "disable-injects",
        ),
        (
            [HOSTS[0]],
            [node("watch") | {"general": {"hostname": "watch", "do_not_boot": True}}],
            "does not boot",
        ),
        (
            [HOSTS[0]],
            [
                node("watch")
                | {
                    "hardware": {
                        "os_type": "linux",
                        "drives": [{"image": "w.qc2", "inject_partition": 0}],
                    }
                }
            ],
            "inject_partition 0",
        ),
        (
            [HOSTS[0]],
            [node("watch") | {"general": {"hostname": "watch", "snapshot": False}}],
            "snapshot false",
        ),
    ],
)
def test_plan_rejects(monkeypatch, tmp_path, hosts, nodes, problem):
    app = make_app(monkeypatch, tmp_path, hosts=hosts, nodes=nodes)
    with pytest.raises((AppError, ValueError), match=problem):
        app.plan()


def test_refusals_come_in_one_error_naming_each_host(monkeypatch, tmp_path):
    hosts = [
        {"hostname": "ghost"},
        {"hostname": "watch", "metadata": {"capture_interface": "eth9"}},
        {"hostname": "purple"},
        {"hostname": "win"},
    ]
    nodes = [*NODES, node("win", os_type="windows")]
    app = make_app(monkeypatch, tmp_path, hosts=hosts, nodes=nodes)

    with pytest.raises(AppError) as ex:
        app.plan()

    message = str(ex.value)
    assert message.startswith("nsm: 3 host(s) can't be configured:")
    assert "  - ghost: not in the topology" in message
    assert "  - watch: no interface 'eth9'" in message
    assert "  - win: os_type 'windows' is not Linux" in message
    assert "purple" not in message


def test_metadata_problems_are_batched_too(monkeypatch, tmp_path):
    hosts = [
        {"hostname": "watch", "metadata": {"capture_interface": "eth0;reboot"}},
        {"hostname": "purple", "metadata": {"parseus": {"https_port": 443}}},
    ]
    with pytest.raises(AppError) as ex:
        make_app(monkeypatch, tmp_path, hosts=hosts).plan()

    message = str(ex.value)
    assert "2 host(s)" in message
    assert "  - watch: invalid metadata for nsm host 'watch'" in message
    assert "  - purple: invalid metadata for nsm host 'purple'" in message
    # A problem's own lines stay indented under its host.
    assert "\n      capture_interface" in message


def test_topology_address_must_be_ipv4(monkeypatch, tmp_path):
    nodes = [node("purple", iface("eth0", "fe80::6"), iface("span", proto="manual"))]
    app = make_app(monkeypatch, tmp_path, hosts=[HOSTS[1]], nodes=nodes)
    with pytest.raises(
        AppError, match="purple: interface 'eth0' address 'fe80::6' is not an IPv4"
    ):
        app.plan()


@pytest.mark.parametrize(
    ("hostname", "env", "problem"),
    [
        ("bad_host", {}, "invalid hostname"),
        ("../etc", {}, "invalid hostname"),
        ("purple", {"lower": "x"}, "not an nsm.env key"),
        ("purple", {"A=B": "x"}, "not an nsm.env key"),
        ("purple", {"MALCOLM_ADMIN_PASSWORD": "pw\nEVIL=1"}, "must be one line"),
    ],
)
def test_host_plan_validates(hostname, env, problem):
    with pytest.raises(ValueError, match=problem) as ex:
        HostPlan(hostname=hostname, env=env)
    assert "EVIL" not in str(ex.value)


def test_host_plan_renders_env_lines():
    plan = HostPlan(hostname="purple", env={"A": "1", "B_2": "two words"})
    assert plan.render() == "A=1\nB_2=two words\n"


@pytest.mark.parametrize(
    ("md", "problem"),
    [
        ({"malcolm": {"admin_user": "bad user"}}, "malcolm.admin_user"),
        ({"malcolm": {"admin_password": "short"}}, "at least 8"),
        ({"malcolm": {"admin_password": "two\nlines"}}, "pattern"),
        ({"parseus": {"integrations": ["Zeek"]}}, "integrations.0"),
        ({"parseus": {"integrations": "zeek"}}, "integrations"),
        ({"parseus": {"integrations": ["zeek", "zeek"]}}, "one twice"),
        ({"parseus": {"expose_ui": "true"}}, "expose_ui"),
        ({"parseus": {"https_port": 443}}, "Malcolm's web UI"),
        ({"parseus": {"http_port": 443}}, "Malcolm's web UI"),
        ({"parseus": {"http_port": 8443}}, "the same"),
        ({"parseus": {"https_port": 70000}}, "https_port"),
        ({"parseus": {"http_port": "80; reboot"}}, "http_port"),
    ],
)
def test_metadata_rejects(md, problem):
    with pytest.raises(ValueError, match="invalid metadata for app 'nsm'") as ex:
        validate_metadata(NsmMetadata, md, "nsm", "app")
    assert problem in str(ex.value)


@pytest.mark.parametrize(
    ("md", "problem"),
    [
        ({"parseus": {"https_port": 443}}, "Malcolm's web UI"),
        (
            {"capture_interface": "a", "ui_interface": "a"},
            "capture interface",
        ),
        ({"capture_interface": "eth0;reboot"}, "capture_interface"),
    ],
)
def test_host_metadata_rejects(md, problem):
    with pytest.raises(ValueError, match="invalid metadata for nsm host 'vm'") as ex:
        validate_metadata(HostSpec, md, "vm", "nsm host")
    assert problem in str(ex.value)


def test_a_host_needs_no_metadata(monkeypatch, tmp_path):
    hosts = [{"hostname": "purple"}]
    env = envs(make_app(monkeypatch, tmp_path, hosts=hosts))["purple"]
    assert env == {
        "MALCOLM_ADMIN_USER": "admin",
        **ICS,
        "PARSEUS_INTEGRATIONS": "zeek",
        **PORTS,
        "PARSEUS_ADDRESS": "10.0.0.6",
    }
