from contextlib import nullcontext
from pathlib import Path

import pytest

from phenix_apps.common import mmcapture
from phenix_apps.common.error import AppError
from phenix_apps.common.tests.capture_listing import (
    CAPTURE_HEADER,
    NAMESPACE_HEADER,
    answer,
    listing,
)


class OldPackageMM:
    """A client of a minimega Python package before 3.4.0. `answers` are of the hosts
    of the experiment's namespace, and `head` of the connected node."""

    def __init__(self, *answers, head="minimega 3.4.0 a b"):
        self.answers, self.head = answers, head

    def version(self):
        return [{"Response": a} for a in self.answers]

    def namespace(self, name):
        assert name == "minimega"
        return nullcontext(type(self)(self.head))


class VersionMM(OldPackageMM):
    def capture_pcap_namespace(self, filename=None, option=None):
        return []


@pytest.mark.parametrize(
    ("answer", "version"),
    [
        ("minimega 3.4.0 abc 2026-12-01", (3, 4, 0)),
        ("minimega v3.4.0-rc1 abc 2026-12-01", (3, 4, 0)),
        ("minimega 3.10.2 abc 2027-01-01", (3, 10, 2)),
        ("minimega 3.3.0", (3, 3, 0)),
        ("minimega", None),
        ("minimega dev abc", None),
        ("", None),
    ],
)
def test_parse_version(answer, version):
    assert mmcapture.parse_version(answer) == version


@pytest.mark.parametrize(
    ("answers", "available"),
    [
        (["minimega 3.4.0 a b"], True),
        (["minimega 3.4.0-rc1 a b"], True),
        (["minimega 3.5.1 a b", "minimega 3.4.0 a b"], True),
        (["minimega 3.3.0 a b"], False),
        (["minimega 3.4.0 a b", "minimega 3.3.0 a b"], False),
        (["minimega 3.4.0 a b", "unknown"], False),
    ],
)
def test_capture_support_follows_the_oldest_node(answers, available):
    assert mmcapture.capture_support(VersionMM(*answers)).available is available


@pytest.mark.parametrize("head", ["minimega 3.3.0 a b", "unknown"])
def test_capture_support_reads_the_head_node_outside_the_namespace(head):
    mm = VersionMM("minimega 3.4.0 a b", head=head)

    assert mmcapture.capture_support(mm).available is False


def test_capture_support_without_an_answer_is_unsupported():
    class SilentMM(VersionMM):
        def version(self):
            return None

    support = mmcapture.capture_support(SilentMM())

    assert support.available is False
    assert "cannot read the minimega version (no answer)" in support.reason


def test_capture_support_names_the_oldest_version_and_the_minimum():
    support = mmcapture.capture_support(
        VersionMM("minimega 3.4.0 a b", "minimega 3.3.0 a b")
    )

    assert support.version == "3.3.0"
    assert support.reason == (
        "requires minimega 3.4.0 or later; the oldest node runs 3.3.0"
    )


def test_capture_support_ignores_a_node_that_answers_with_an_error():
    class ErrorMM(VersionMM):
        def version(self):
            return [
                {"Response": "minimega 3.4.0 a b"},
                {"Response": "", "Error": "node down"},
            ]

    assert mmcapture.capture_support(ErrorMM()).available is True


def test_capture_support_needs_the_python_package_too():
    support = mmcapture.capture_support(OldPackageMM("minimega 3.4.0 a b"))

    assert support.available is False
    assert support.reason == (
        "requires the minimega Python package 3.4.0 or later; the installed one is older"
    )


def test_require_raises_with_the_reason():
    support = mmcapture.capture_support(VersionMM("minimega 3.3.0 a b"))

    with pytest.raises(RuntimeError, match=r"format: pcapng requires minimega 3\.4\.0"):
        support.require("format: pcapng")
    mmcapture.capture_support(VersionMM("minimega 3.4.0 a b")).require("anything")


def test_capture_options_builds_one_string_in_a_fixed_order():
    options = mmcapture.capture_options(
        filter="tcp port 80",
        snaplen=128,
        format="pcapng",
        vlans=["EXP_1", "EXP_2"],
        vms=["aa", "bb"],
        bridges=["phenix"],
    )

    assert options == (
        "format=pcapng vlans=EXP_1,EXP_2 bridges=phenix vms=aa,bb "
        "filter='tcp port 80' snaplen=128"
    )


def test_capture_options_always_gives_the_snaplen():
    # without it, minimega uses the snaplen of the namespace
    assert mmcapture.capture_options() == "snaplen=1600"
    assert mmcapture.capture_options(snaplen=0, filter="") == "snaplen=1600"


@pytest.mark.parametrize("snaplen", [1, 13, 262145, -5])
def test_capture_options_refuses_a_snaplen_minimega_would_refuse(snaplen):
    with pytest.raises(ValueError, match="14 to 262144"):
        mmcapture.capture_options(snaplen=snaplen)


@pytest.mark.parametrize("snaplen", [14, 1600, 262144])
def test_capture_options_accepts_the_snaplen_range(snaplen):
    assert mmcapture.capture_options(snaplen=snaplen) == f"snaplen={snaplen}"


def test_a_namespace_capture_has_a_smaller_snaplen_limit():
    limit = mmcapture.MAX_NAMESPACE_SNAPLEN

    assert mmcapture.capture_options(snaplen=limit, max_snaplen=limit)
    with pytest.raises(ValueError, match="14 to 65535"):
        mmcapture.capture_options(snaplen=limit + 1, max_snaplen=limit)


@pytest.mark.parametrize(
    "kwargs",
    [
        {"filter": "it's"},
        {"filter": "a#b"},
        {"filter": "host $HOME"},
        *({"vlans": [f"a{char}b"]} for char in " ,'\"\\#$\t\x01\x7f"),
        {"vlans": [""]},
        {"vms": ["a/b"]},
        {"bridges": ["a/b"]},
        {"vms": ["a b", "c"]},
        {"bridges": ["a'b"]},
        {"format": "pcapng filter=x"},
    ],
)
def test_capture_options_refuses_text_minimega_would_misread(kwargs):
    with pytest.raises(AppError):
        mmcapture.capture_options(**kwargs)


@pytest.mark.parametrize("char", " \t\n'\"\\#$")
def test_check_folder_refuses_text_minimega_would_misread(char):
    with pytest.raises(AppError, match="rename the component"):
        mmcapture.check_folder(Path(f"/files/scorch/run-0/a{char}b/loop-0-count-0"))


def test_check_folder_takes_a_usual_component_name():
    mmcapture.check_folder(Path("/files/scorch/run-0/pcap_1.a-b/loop-0-count-0"))


def test_capture_options_takes_the_vlan_names_that_minimega_takes():
    options = mmcapture.capture_options(vlans=["corp/dmz", "a@b", "OT&IT"])

    assert options == "vlans=corp/dmz,a@b,OT&IT snaplen=1600"


def test_capture_options_refuses_a_comma_inside_a_name():
    with pytest.raises(AppError, match="invalid vlan 'a,b'"):
        mmcapture.capture_options(vlans=["a,b"])


def test_rows_use_the_header_not_the_position():
    resp = [
        {
            "Host": "node1",
            "Header": ["state", "id", "path"],
            "Tabular": [["running", "3", "/f.pcap"]],
        },
        {"Header": ["path", "extra", "id"], "Tabular": [["/g.pcap", "x", "4"]]},
        {"Header": ["id"], "Tabular": [["5", "dropped"]]},
        {"Tabular": [["no", "header"]]},
        "not a response",
    ]

    assert mmcapture.rows(resp) == [
        {"state": "running", "id": "3", "path": "/f.pcap", "host": "node1"},
        {"path": "/g.pcap", "extra": "x", "id": "4", "host": ""},
        {"id": "5", "host": ""},
        {"host": ""},
    ]
    assert mmcapture.rows(None) == []


def test_path_helpers():
    row = {"path": "/files/run/a.pcap"}

    assert mmcapture.path_of(row) == Path("/files/run/a.pcap")
    assert mmcapture.path_of({"path": ""}) is None
    assert mmcapture.is_under(row, Path("/files/run"))
    assert not mmcapture.is_under(row, Path("/files/run2"))
    assert not mmcapture.is_under({}, Path("/files"))


def test_is_vm_reads_the_name_and_the_interface():
    row = {"interface": "web:1"}

    assert mmcapture.is_vm(row, "web")
    assert mmcapture.is_vm(row, "web", 1)
    assert not mmcapture.is_vm(row, "web", 0)
    assert not mmcapture.is_vm(row, "web1")
    assert not mmcapture.is_vm({"interface": ""}, "web")
    assert mmcapture.is_vm(row, "all")
    assert mmcapture.is_vm(row, "all", 1)
    assert not mmcapture.is_vm(row, "all", 0)
    # a bridge capture has no interface
    assert not mmcapture.is_vm({"interface": ""}, "all")
    assert not mmcapture.is_vm({}, "all")


def test_latest_keeps_a_file_that_a_later_listing_leaves_out():
    first = [{"path": "/a", "state": "failed"}, {"path": "/b", "state": "running"}]
    final = [{"path": "/b", "state": "stopped"}, {"path": "", "member": "node1"}]

    assert mmcapture.latest(first, final) == [
        {"path": "/a", "state": "failed"},
        {"path": "/b", "state": "stopped"},
    ]


class DeleteMM:
    def __init__(self):
        self.calls = []

    def echo(self, text):
        return answer(text)

    def capture_pcap_delete_id(self, ident):
        self.calls.append(("id", ident))
        return answer()

    def mesh_send(self, host, command):
        self.calls.append((host, command))
        return answer()

    def capture_pcap_delete_namespace(self, ident):
        self.calls.append(("namespace", ident))
        final = [{"id": ident, "path": "/n", "state": "stopped"}]
        return listing(final, NAMESPACE_HEADER)


def test_delete_stops_each_capture_on_its_own_host():
    mm = DeleteMM()
    rows = [{"id": "4", "path": "/a"}, {"id": "4", "path": "/b", "host": "node1"}]

    mmcapture.delete(mm, mmcapture.rows(listing(rows, CAPTURE_HEADER)))

    assert mm.calls == [("id", "4"), ("node1", "capture pcap delete id 4")]


def test_delete_namespace_returns_the_final_rows():
    mm = DeleteMM()

    (final,) = mmcapture.delete_namespace(mm, [{"id": "7", "path": "/n"}])

    assert mm.calls == [("namespace", "7")]
    assert (final["path"], final["state"]) == ("/n", "stopped")


def test_summarize_keeps_state_and_counters_as_numbers():
    row = {"state": "stopped", "packets": "12", "kdrops": "", "path": "/f"}

    assert mmcapture.summarize(row) == {
        "minimega_state": "stopped",
        "minimega_packets": 12,
    }


def test_check_final_raises_with_minimegas_error():
    rows = [
        {"state": "stopped", "path": "/a.pcap"},
        {"state": "failed", "error": "disk full", "path": "/b.pcap"},
        {"state": "orphaned", "path": "/c.pcap"},
    ]

    with pytest.raises(RuntimeError) as err:
        mmcapture.check_final(rows)

    assert "/b.pcap: failed: disk full" in str(err.value)
    assert "/c.pcap: orphaned: no error given" in str(err.value)
    assert "/a.pcap" not in str(err.value)


def test_check_final_accepts_old_rows_with_no_state():
    mmcapture.check_final([{"path": "/a.pcap"}])


@pytest.mark.parametrize(
    ("out", "count"),
    [("[]", 0), ("[a]", 1), ("[a, b]", 2), (" [a,b,c] \n", 3)],
)
def test_count_mirrors(out, count):
    assert mmcapture.count_mirrors(out) == count


@pytest.mark.parametrize("out", ["", "no bridge named x", "a, b"])
def test_count_mirrors_refuses_other_text(out):
    with pytest.raises(ValueError, match="cannot read the Open vSwitch mirror list"):
        mmcapture.count_mirrors(out)


def test_namespace_vlans():
    status = {"MGMT": 1, "mgmt2": 2, "EXP_2": 102, "EXP_1": 101}

    assert mmcapture.namespace_vlans(None, status) == ["EXP_1", "EXP_2", "mgmt2"]
    assert mmcapture.namespace_vlans(["MGMT"], status) == ["MGMT"]
    with pytest.raises(ValueError, match="no VLAN besides MGMT"):
        mmcapture.namespace_vlans(None, {"mgmt": 1})
    with pytest.raises(ValueError, match="no VLAN besides MGMT"):
        mmcapture.namespace_vlans(None, None)


def test_namespace_vlans_adds_the_numbers_of_the_topology():
    def node(*vlans):
        return {"network": {"interfaces": [{"vlan": v} for v in vlans]}}

    nodes = [
        {},
        {"network": None},
        {"network": {"interfaces": [{"name": "eth0"}]}},
        node("EXP_1", "101", 20, "20", "4095", None, ""),
        # the ID of MGMT, outside minimega's range, and a name with no alias
        node("1", "0", "4096", "-5", "external"),
    ]

    assert mmcapture.namespace_vlans(None, {"MGMT": 1, "EXP_1": 101}, nodes) == [
        "EXP_1",
        "20",
        "4095",
    ]
    assert mmcapture.namespace_vlans(None, None, nodes[-2:-1]) == ["20", "101", "4095"]
    assert mmcapture.namespace_vlans(["A"], {}, nodes) == ["A"]
