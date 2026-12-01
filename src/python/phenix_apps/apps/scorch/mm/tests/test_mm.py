import re
import subprocess
from contextlib import nullcontext
from datetime import UTC, datetime
from pathlib import Path

import pytest
from box import Box

from phenix_apps.apps.scorch.app import parse_metadata, validate_metadata
from phenix_apps.apps.scorch.mm.mm import (
    MM,
    MMMetadata,
    StopVMCapture,
    _capture_file,
)
from phenix_apps.common import utils
from phenix_apps.common.error import AppError
from phenix_apps.common.tests.capture_listing import (
    CAPTURE_HEADER,
    NAMESPACE_HEADER,
    answer,
    listing,
)
from phenix_apps.testing.readme import readme_components

README = Path(__file__).parents[1] / "README.md"


def test_readme_examples_are_valid_and_clean():
    examples = readme_components(README, "mm")
    assert len(examples) == 3

    for cmp in examples:
        _, warnings = validate_metadata(MMMetadata, cmp["metadata"], cmp["name"])
        assert warnings == []


def test_old_forms_still_work():
    md = {
        "start": None,
        "stop": [{"type": "stop_capture", "capture": {"bridge": "phenix"}}],
        "vms": [
            {
                "hostname": "a",
                "cleanup": None,
                "start": [
                    {"type": "connect", "connect": {"interface": 1, "vlan": 101}},
                    {"type": "stop_capture"},
                ],
            }
        ],
    }
    config, warnings = validate_metadata(MMMetadata, md, "m")

    assert warnings == []
    assert config.start == []
    assert config.vms[0].cleanup == []
    connect = config.vms[0].start[0].connect
    assert connect is not None
    assert (connect.interface, connect.vlan) == (1, 101)


@pytest.mark.parametrize(
    ("md", "warning"),
    [
        (
            {
                "stop": [
                    {
                        "type": "stop_capture",
                        "capture": {"bridge": "p", "filename": "x y"},
                    }
                ]
            },
            "stop.0.capture.filename: unknown key, ignored",
        ),
        (
            {"vms": [{"hostname": "a", "start": [{"type": "start", "connect": {}}]}]},
            "vms.0.start.0.connect: unknown key, ignored",
        ),
    ],
)
def test_fields_a_command_never_read_only_warn(md, warning):
    _, warnings = validate_metadata(MMMetadata, md, "m")
    assert warnings[0].startswith(warning)


@pytest.mark.parametrize("hostname", ["vm[1-3]", "a,b", "*"])
def test_minimega_vm_targets_are_accepted(hostname):
    md = {"vms": [{"hostname": hostname, "start": [{"type": "start"}]}]}
    parse_metadata(MMMetadata, md, "m")


def test_stop_capture_block_is_optional():
    md = {"vms": [{"hostname": "a", "stop": [{"type": "stop_capture"}]}]}
    config = parse_metadata(MMMetadata, md, "m")
    assert config.vms[0].stop[0].capture is None


@pytest.mark.parametrize("capture", [False, ""])
def test_stop_capture_block_must_be_a_mapping(capture):
    md = {
        "vms": [
            {"hostname": "a", "stop": [{"type": "stop_capture", "capture": capture}]}
        ]
    }
    with pytest.raises(ValueError, match="capture"):
        parse_metadata(MMMetadata, md, "m")


@pytest.mark.parametrize("convert", ["maybe", None, {}])
def test_convert_must_be_a_bool(convert):
    cap = {"bridge": "p", "convert": convert}
    md = {"stop": [{"type": "stop_capture", "capture": cap}]}
    with pytest.raises(ValueError, match="convert"):
        parse_metadata(MMMetadata, md, "m")


def test_capture_file_adds_pcap():
    assert _capture_file("c") == "c.pcap"
    assert _capture_file("c.PCAP") == "c.PCAP"


def test_default_capture_name_with_a_vm_pattern_is_refused():
    with pytest.raises(ValueError, match=r"set capture\.filename"):
        _capture_file("vm[1-3]-0-t.pcap", default=True)
    assert _capture_file("vm1-0-t", default=True) == "vm1-0-t.pcap"


@pytest.mark.parametrize(
    ("cap", "field"),
    [
        ({"bridge": "phenix; shell id"}, "bridge"),
        ({"bridge": "phenix", "filename": "cap file.pcap"}, "filename"),
        ({"bridge": "phenix", "filename": "/tmp/x/cap.pcap"}, "filename"),
        ({"bridge": "phenix", "filename": ""}, "filename"),
        ({"bridge": "phenix", "filter": ""}, "filter"),
        ({"bridge": "phenix", "filter": "  "}, "filter"),
        ({"bridge": "phenix", "filter": '"port 80"'}, "filter"),
        ({"bridge": "phenix", "filter": "port 80' quit '"}, "filter"),
        ({"bridge": "phenix", "snaplen": -1}, "snaplen"),
    ],
)
def test_values_spliced_into_minimega_commands_are_checked(cap, field):
    md = {"start": [{"type": "start_capture", "capture": cap}]}
    with pytest.raises(ValueError, match=rf"start\.0\.start_capture\.capture\.{field}"):
        parse_metadata(MMMetadata, md, "m")


OLD = "minimega 3.3.0 abc123 2026-01-01"
NEW = "minimega 3.4.0 def456 2026-12-01"


class FakeMinimega:
    """Records every call as (name, *args), with the keyword arguments as a
    last dict. By default it is a minimega 3.3.0, which has no capture options.
    `rows` are of `capture`, and `namespace_rows` of `capture pcap namespace`."""

    def __init__(self, version=OLD, rows=(), namespace_rows=(), replies=None):
        self.calls: list[tuple] = []
        self.answer, self.replies = version, replies or {}
        self.rows, self.namespace_rows = list(rows), list(namespace_rows)

    def version(self):
        return [{"Response": self.answer}]

    def namespace(self, name):
        return nullcontext(self)

    def echo(self, text):
        return answer(text)

    def __getattr__(self, name):
        def call(*args, **kwargs):
            self.calls.append((name, *args, *([kwargs] if kwargs else [])))

        return call

    def capture(self):
        return listing(self.rows, CAPTURE_HEADER)

    def capture_pcap_namespace(self, filename=None, option=None):
        if filename is None:
            return listing(self.namespace_rows, NAMESPACE_HEADER)
        Path(filename).touch()  # as minimega does at the start
        self.calls.append(("capture_pcap_namespace", Path(filename).name, option))
        return None

    def capture_pcap_delete_id(self, ident):
        self.calls.append(("capture_pcap_delete_id", ident))
        return answer()

    def capture_pcap_delete_namespace(self, ident):
        self.calls.append(("capture_pcap_delete_namespace", ident))
        return listing(self.replies.get(ident, []), NAMESPACE_HEADER)


# an older minimega writes only pcap, also to a file with a .pcapng name
@pytest.mark.parametrize(
    ("filename", "written"), [("c", "c.pcap"), ("c.pcapng", "c.pcapng.pcap")]
)
@pytest.mark.parametrize("target", ["bridge", "vm"])
def test_old_minimega_start_sets_and_resets_the_options(
    tmp_path, target, filename, written
):
    cap = {"filter": "port 80", "snaplen": 90, "filename": filename}
    md = _bridge_start(**cap) if target == "bridge" else _vm_start(**cap)
    component = _component(tmp_path, md)

    component.start()

    path = str(component.base_dir / written)
    assert component.mm.calls == [
        ("capture_pcap_filter", "'port 80'"),
        ("capture_pcap_snaplen", 90),
        ("mesh_send", "all", f"shell mkdir -p {component.base_dir}"),
        ("capture_pcap_bridge", "phenix", path)
        if target == "bridge"
        else ("capture_pcap_vm", "a", "0", path),
        # match-all, never "": minimega drops an empty argument under a namespace
        ("capture_pcap_filter", "'len >= 0'"),
        ("capture_pcap_snaplen", 0),
    ]


def test_vm_start_capture_default_name_is_checked_up_front():
    cap = {"type": "start_capture", "capture": {"interface": 0}}
    md = {"vms": [{"hostname": "vm[1-3]", "start": [cap]}]}
    with pytest.raises(ValueError, match=r"set capture\.filename"):
        parse_metadata(MMMetadata, md, "m")

    cap["capture"]["filename"] = "c"
    parse_metadata(MMMetadata, md, "m")
    md["vms"][0]["hostname"] = "vm1"
    del cap["capture"]["filename"]
    parse_metadata(MMMetadata, md, "m")


def _component(tmp_path, md, mm=None):
    component = MM.__new__(MM)
    component.config = parse_metadata(MMMetadata, md, "m")
    component.base_dir = tmp_path / "run"
    component.base_dir.mkdir()
    component.root_dir = tmp_path
    component.mm = mm or FakeMinimega()
    return component


@pytest.mark.parametrize("filter_", ["a\\b", "a#b", "it's", 'a"b', "a\nb", "a $B"])
def test_filter_minimega_would_misread_is_refused(filter_):
    cap = {"bridge": "phenix", "filter": filter_}
    md = {"start": [{"type": "start_capture", "capture": cap}]}
    with pytest.raises(ValueError, match="filter"):
        parse_metadata(MMMetadata, md, "m")


@pytest.mark.parametrize(("iface", "expect"), [(1, 1), (None, None)])
def test_vm_stop_capture_can_target_an_interface(tmp_path, iface, expect):
    cap = {} if iface is None else {"interface": iface}
    md = {
        "vms": [{"hostname": "a", "stop": [{"type": "stop_capture", "capture": cap}]}]
    }
    component = _component(tmp_path, md)
    component.stop()
    assert ("capture_pcap_delete_vm", "a", expect) in component.mm.calls


def test_unstopped_capture_only_warns(tmp_path, monkeypatch):
    warnings = []
    monkeypatch.setattr("phenix_apps.apps.scorch.mm.mm.logger.warning", warnings.append)
    start = {"type": "start_capture", "capture": {"bridge": "phenix", "filename": "c"}}
    vm_start = {"type": "start_capture", "capture": {"interface": 0, "filename": "d"}}
    md = {
        "start": [start],
        "vms": [
            {"hostname": "a", "start": [vm_start], "stop": [{"type": "stop_capture"}]}
        ],
    }
    _component(tmp_path, md).start()
    assert len(warnings) == 1
    assert "bridge phenix" in warnings[0]  # the VM one is stopped by the stop stage


@pytest.mark.parametrize(
    ("stop", "warned"),
    [
        ({"bridge": "all"}, ["VM a interface 0"]),
        ({"hostname": "all"}, ["bridge phenix"]),
        ({"hostname": "all", "interface": 0}, ["bridge phenix"]),
        ({"hostname": "all", "interface": 1}, ["bridge phenix", "VM a interface 0"]),
    ],
)
def test_a_stop_of_all_counts_for_each_target_of_its_kind(
    tmp_path, monkeypatch, stop, warned
):
    warnings = []
    monkeypatch.setattr("phenix_apps.apps.scorch.mm.mm.logger.warning", warnings.append)
    md = _bridge_start(filename="c") | _vm_start(filename="d")
    host = stop.pop("hostname", None)
    cmd = {"type": "stop_capture", "capture": stop}
    if host:
        md["vms"].append({"hostname": host, "stop": [cmd]})
    else:
        md["stop"] = [cmd]

    _component(tmp_path, md).start()

    assert [re.findall("capture on (.*) started", w)[0] for w in warnings] == warned


class ConvertMinimega(FakeMinimega):
    def __init__(self, running=()):
        super().__init__(rows=[{"type": "pcap", "path": p} for p in running])

    def file_status(self):
        return [{"Tabular": []}]


def _convert_md():
    cap = {"bridge": "phenix", "convert": True}
    return {
        "transfer_poll_interval": 0.001,
        "stop": [{"type": "stop_capture", "capture": cap}],
    }


def test_convert_skips_running_and_failed_captures(tmp_path, monkeypatch):
    component = _component(tmp_path, _convert_md())
    run = component.base_dir
    for name in ("done", "live", "bad"):
        (run / f"{name}.pcap").write_bytes(b"x")
    (run / "done.pcap.jsonl").write_text("old")
    component.mm = ConvertMinimega(running=[str(run / "live.pcap")])

    def fake_run(cmd, stdout, **_):
        stdout.write(b"{}")
        return subprocess.CompletedProcess(cmd, 1 if cmd[2].endswith("bad.pcap") else 0)

    monkeypatch.setattr(subprocess, "run", fake_run)
    errors = []
    monkeypatch.setattr("phenix_apps.apps.scorch.mm.mm.logger.error", errors.append)

    component.stop()  # a failed conversion is logged, never raised

    assert sorted(p.name for p in run.iterdir()) == [
        "bad.pcap",
        "done.pcap",
        "done.pcap.jsonl",
        "live.pcap",
    ]
    assert (run / "done.pcap.jsonl").read_text() == "old"
    assert len(errors) == 1
    assert "bad.pcap" in errors[0]


def test_convert_timeout_is_logged_not_raised(tmp_path, monkeypatch):
    md = _convert_md() | {"convert_timeout": 0.01}
    component = _component(tmp_path, md)
    component.mm.file_status = lambda: [{"Tabular": [["f"]]}]
    errors = []
    monkeypatch.setattr("phenix_apps.apps.scorch.mm.mm.logger.error", errors.append)

    component.stop()

    assert "not done" in errors[0]


def _modern(tmp_path, md, rows=(), namespace_rows=(), replies=None, vlans=None):
    mm = FakeMinimega(NEW, rows, namespace_rows, replies)
    component = _component(tmp_path, md, mm)
    component.base_dir = tmp_path / "cmp" / "loop-1"
    component.base_dir.mkdir(parents=True)
    component.exp_name = "exp1"
    nodes = [{"general": {"hostname": name}} for name in ("aa", "bb")]
    component.experiment = Box(
        {"status": {"vlans": vlans or {}}, "spec": {"topology": {"nodes": nodes}}}
    )
    return component


def _bridge_start(**cap):
    return {
        "start": [{"type": "start_capture", "capture": {"bridge": "phenix", **cap}}]
    }


def _vm_start(**cap):
    start = {"type": "start_capture", "capture": {"interface": 0, **cap}}
    return {"vms": [{"hostname": "a", "start": [start]}]}


def _namespace_start(**cap):
    return {"start": [{"type": "start_namespace_capture", "capture": cap}]}


@pytest.mark.parametrize("version", [NEW, OLD])
@pytest.mark.parametrize("start", [_bridge_start, _vm_start, _namespace_start])
def test_start_refuses_a_component_name_that_changes_the_command(
    tmp_path, start, version
):
    component = _modern(tmp_path, start())
    component.mm.answer = version
    component.base_dir = tmp_path / "cap maxsize=1 #" / "loop-1"

    with pytest.raises(AppError, match="rename the component"):
        component.start()

    assert component.mm.calls == []


@pytest.mark.parametrize("hostname", ["$HOME", "vm${N}"])
def test_vm_target_refuses_an_environment_variable(hostname):
    with pytest.raises(ValueError, match="hostname"):
        parse_metadata(MMMetadata, {"vms": [{"hostname": hostname}]}, "m")


def test_stop_works_with_a_component_name_that_a_start_refuses(tmp_path):
    md = {"vms": [{"hostname": "a", "stop": [{"type": "stop_capture"}]}]}
    component = _modern(tmp_path, md)
    component.base_dir = tmp_path / "my captures" / "loop-1"

    component.stop()

    assert component.mm.calls


def test_capture_file_adds_the_extension_of_the_format():
    assert _capture_file("c", "pcapng") == "c.pcapng"
    assert _capture_file("c.PCAPNG", "pcapng") == "c.PCAPNG"
    assert _capture_file("c", "pcap") == "c.pcap"
    assert _capture_file("vm1-0-t", "pcapng", default=True) == "vm1-0-t.pcapng"


@pytest.mark.parametrize("fmt", ["pcap", "pcapng"])
@pytest.mark.parametrize(
    ("start", "prefix"),
    [
        (_bridge_start, "phenix"),
        (_vm_start, "a-0"),
        (_namespace_start, "exp1-namespace"),
    ],
)
def test_default_name_has_one_extension(tmp_path, start, prefix, fmt):
    component = _modern(tmp_path, start(format=fmt), vlans={"EXP_1": 101})

    component.start()

    (call,) = component.mm.calls
    (path,) = [c for c in call if str(c).endswith(fmt)]
    time = r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"
    assert re.fullmatch(rf"{prefix}-{time}\.{fmt}", Path(path).name)


@pytest.mark.parametrize(
    ("cap", "message"),
    [
        ({"format": "pcapng", "filename": "c.pcap"}, "ends in .pcap"),
        ({"format": "pcap", "filename": "c.pcapng"}, "ends in .pcapng"),
        ({"format": "pcap", "filename": "c.PCAPNG"}, "ends in .pcapng"),
        ({"format": "tiff"}, "format"),
    ],
)
def test_format_must_match_the_file_name(cap, message):
    with pytest.raises(ValueError, match=message):
        parse_metadata(MMMetadata, _bridge_start(**cap), "m")


def test_bridge_capture_with_minimega_3_4_passes_options_and_sets_nothing(tmp_path):
    component = _modern(
        tmp_path, _bridge_start(filter="port 80", snaplen=100, filename="c")
    )

    component.start()

    assert component.mm.calls == [
        (
            "capture_pcap_bridge",
            "phenix",
            str(tmp_path / "cmp" / "loop-1" / "c.pcap"),
            {"option": "format=pcap filter='port 80' snaplen=100"},
        )
    ]


@pytest.mark.parametrize("filename", ["c.pcapng", "c.PCAPNG"])
def test_a_pcapng_file_name_picks_the_format(tmp_path, filename):
    component = _modern(tmp_path, _bridge_start(filename=filename))

    component.start()

    (call,) = component.mm.calls
    assert Path(call[2]).name == filename
    assert call[3] == {"option": "format=pcapng snaplen=1600"}


def test_vm_capture_with_minimega_3_4_passes_options_and_makes_no_folder(tmp_path):
    cap = {"interface": 1, "filename": "d", "format": "pcapng", "snaplen": 64}
    md = {
        "vms": [{"hostname": "a", "start": [{"type": "start_capture", "capture": cap}]}]
    }
    component = _modern(tmp_path, md)

    component.start()

    assert component.mm.calls == [
        (
            "capture_pcap_vm",
            "a",
            "1",
            str(tmp_path / "cmp" / "loop-1" / "d.pcapng"),
            {"option": "format=pcapng snaplen=64"},
        )
    ]


@pytest.mark.parametrize("start", [_bridge_start, _vm_start])
def test_pcapng_fails_before_any_command_on_an_old_minimega(tmp_path, start):
    md = start(format="pcapng")
    md.setdefault("vms", []).insert(0, {"hostname": "a", "start": [{"type": "start"}]})
    component = _component(tmp_path, md)

    with pytest.raises(RuntimeError, match=r"format: pcapng requires minimega 3\.4\.0"):
        component.start()

    assert component.mm.calls == []


def test_bridge_stop_with_an_old_minimega_deletes_the_bridge(tmp_path):
    md = {"stop": [{"type": "stop_capture", "capture": {"bridge": "phenix"}}]}
    component = _component(tmp_path, md)

    component.stop()

    assert component.mm.calls == [
        ("capture_pcap_delete_bridge", "phenix"),
        ("file_get", "run"),
    ]


def _row(tmp_path, ident, name, **extra):
    return {
        "bridge": "phenix",
        "type": "pcap",
        "id": ident,
        "state": "running",
        "path": str(tmp_path / name),
        **extra,
    }


def test_bridge_stop_with_minimega_3_4_ends_only_this_components_captures(tmp_path):
    rows = [
        _row(tmp_path, "1", "cmp/loop-1/a.pcap"),
        _row(tmp_path, "2", "cmp2/b.pcap"),
        _row(tmp_path, "3", "cmp/loop-1/vm.pcap", interface="web:0"),
        {**_row(tmp_path, "4", "cmp/loop-1/c.pcap"), "bridge": "other"},
    ]
    md = {"stop": [{"type": "stop_capture", "capture": {"bridge": "phenix"}}]}
    component = _modern(tmp_path, md, rows)

    component.stop()

    # the head node has the file already
    assert component.mm.calls == [("capture_pcap_delete_id", "1")]


def _bridge_command(text):
    kind, bridge = text.split()
    return {"type": f"{kind}_capture", "capture": {"bridge": bridge}}


VM_STOP_CONVERT = {"type": "stop_capture", "capture": {"convert": True}}


def _head_outside(component):
    """minimega lists only the captures of the namespace's hosts."""

    component.mm.capture = lambda: [
        {"Host": "compute1", "Header": CAPTURE_HEADER, "Tabular": []}
    ]
    return component


def test_bridge_stop_with_the_head_outside_the_namespace_uses_the_bridge(tmp_path):
    md = {"stop": [_bridge_command("stop phenix")]}
    component = _head_outside(_modern(tmp_path, md))

    component.stop()

    assert component.mm.calls == [("capture_pcap_delete_bridge", "phenix")]


# br2 can start before the stage of the stop, or in it
@pytest.mark.parametrize("br2_stage", ["start", "stop"])
@pytest.mark.parametrize("bridge", ["phenix", "all"])
def test_convert_with_the_head_outside_the_namespace(
    tmp_path, monkeypatch, bridge, br2_stage
):
    md = {
        "start": [_bridge_command("start phenix")],
        "stop": [_bridge_command(f"stop {bridge}")],
        "cleanup": [_bridge_command("stop br2")],
    }
    br2 = _bridge_command("start br2")
    br2["capture"]["filename"] = "c"
    md[br2_stage].insert(0, br2)
    for stage in ("stop", "cleanup"):
        md[stage][-1]["capture"]["convert"] = True
    component = _head_outside(_modern(tmp_path, md))
    (tmp_path / "cmp/loop-0").mkdir()
    earlier = tmp_path / "cmp/loop-0/phenix-2026-01-02T03:04:05Z.pcap"
    current = tmp_path / "cmp/loop-1/c.pcap"
    # the capture of a bridge that the metadata does not name
    other = tmp_path / "cmp/loop-0/phenix-2-2026-01-02T03:04:05Z.pcap"
    for path in (earlier, current, other):
        path.write_bytes(b"x")
    converted = _fake_tshark(monkeypatch)

    component.stop()

    stopped = [earlier, current] if bridge == "all" else [earlier]
    assert converted == [str(p) for p in stopped]

    component.cleanup()

    assert converted == [str(earlier), str(current)]


@pytest.mark.parametrize(
    ("commands", "live"),
    [
        (["start phenix", "start br2"], ["phenix", "br2"]),
        (["start phenix", "start br2", "stop br2"], ["phenix"]),
        (["start phenix", "start br2", "stop all"], []),
        (["stop br2", "start br2"], ["br2"]),
    ],
)
def test_bridge_captures_before_a_stage(tmp_path, commands, live):
    md = {
        "start": [_bridge_command(c) for c in commands],
        "stop": [_bridge_command("start later")],
    }

    found = _component(tmp_path, md)._bridge_captures_before("stop")

    assert [cap.bridge for cap in found] == live


@pytest.mark.parametrize(
    ("filenames", "files"),
    [
        (["a", "b"], ["a.pcap", "b.pcap"]),
        (["a.pcapng", "b.pcapng"], ["a.pcapng", "b.pcapng"]),
        ([None] * 3, [f"phenix-2026-01-02T03:04:0{n}Z.pcap" for n in (5, 6, 7)]),
    ],
)
def test_convert_skips_only_the_running_captures_of_a_bridge(
    tmp_path, monkeypatch, filenames, files
):
    first, *others = [_bridge_command("start phenix") for _ in filenames]
    for cmd, filename in zip([first, *others], filenames, strict=True):
        cmd["capture"]["filename"] = filename
    md = {
        "start": [first, _bridge_command("stop phenix"), *others],
        "vms": [{"hostname": "web", "stop": [VM_STOP_CONVERT]}],
    }
    component = _head_outside(_modern(tmp_path, md))
    for name in files:
        (tmp_path / "cmp/loop-1" / name).write_bytes(b"x")
    converted = _fake_tshark(monkeypatch)

    component.stop()

    assert converted == [str(tmp_path / "cmp/loop-1" / files[0])]


def test_convert_skips_a_running_capture_that_an_inner_loop_followed(
    tmp_path, monkeypatch
):
    # the run starts the component, then its loop starts it again in its own folder
    md = {
        "start": [_bridge_command("start phenix")],
        "vms": [{"hostname": "web", "stop": [VM_STOP_CONVERT]}],
    }
    component = _head_outside(_modern(tmp_path, md))
    (tmp_path / "cmp/loop-2").mkdir()
    for name in (
        "loop-1/phenix-2026-01-02T03:04:05Z",
        "loop-2/phenix-2026-01-02T03:04:06Z",
    ):
        (tmp_path / f"cmp/{name}.pcap").write_bytes(b"x")
    converted = _fake_tshark(monkeypatch)

    component.stop()

    assert converted == []


def test_convert_trusts_the_listing_that_has_the_head_node(tmp_path, monkeypatch):
    # something else stopped the capture, so minimega does not list it
    md = {
        "start": [_bridge_command("start phenix")],
        "vms": [{"hostname": "web", "stop": [VM_STOP_CONVERT]}],
    }
    component = _modern(tmp_path, md)
    path = tmp_path / "cmp/loop-1/phenix-2026-01-02T03:04:05Z.pcap"
    path.write_bytes(b"x")
    converted = _fake_tshark(monkeypatch)

    component.stop()

    assert converted == [str(path)]


def test_convert_leaves_the_earlier_capture_of_another_bridge(tmp_path, monkeypatch):
    stop = _bridge_command("stop phenix")
    stop["capture"]["convert"] = True
    md = {
        "start": [_bridge_command("start phenix"), _bridge_command("start br2")],
        "stop": [_bridge_command("stop br2"), stop],
    }
    component = _head_outside(_modern(tmp_path, md))
    (tmp_path / "cmp/loop-0").mkdir()
    *ours, _ = files = [
        tmp_path / f"cmp/loop-0/{name}Z.pcap"
        for name in (
            "phenix-2026-01-02T03:04:05",
            "phenix-2026-01-02T03:04:06",
            "br2-2026-01-02T03:04:05",
        )
    ]
    for path in files:
        path.write_bytes(b"x")
    converted = _fake_tshark(monkeypatch)

    component.stop()

    assert converted == [str(path) for path in ours]


def test_bridge_stop_all_ends_this_components_captures_on_every_bridge(tmp_path):
    rows = [
        _row(tmp_path, "1", "cmp/loop-1/a.pcap"),
        {**_row(tmp_path, "2", "cmp/loop-1/b.pcap"), "bridge": "other"},
        _row(tmp_path, "3", "cmp2/c.pcap"),
        _row(tmp_path, "4", "cmp/loop-1/vm.pcap", interface="web:0"),
    ]
    md = {"stop": [{"type": "stop_capture", "capture": {"bridge": "all"}}]}
    component = _modern(tmp_path, md, rows)

    component.stop()

    assert component.mm.calls == [
        ("capture_pcap_delete_id", "1"),
        ("capture_pcap_delete_id", "2"),
    ]


def test_bridge_stop_all_with_nothing_running_is_not_an_error(tmp_path):
    # as for minimega's own `capture pcap delete bridge all`
    md = {"stop": [{"type": "stop_capture", "capture": {"bridge": "all"}}]}
    component = _modern(tmp_path, md)

    component.stop()

    assert component.mm.calls == []


def _fake_tshark(monkeypatch):
    converted = []

    def fake_run(cmd, stdout, **_):
        converted.append(cmd[2])
        stdout.write(b"{}")
        return subprocess.CompletedProcess(cmd, 0)

    monkeypatch.setattr(subprocess, "run", fake_run)
    return converted


STOP_FORMS = [
    (
        {"stop": [{"type": "stop_capture", "capture": {"bridge": "phenix"}}]},
        "rows",
        {},
        [],
    ),
    (
        {"vms": [{"hostname": "web", "stop": [{"type": "stop_capture"}]}]},
        "rows",
        {"interface": "web:0", "host": "compute1"},
        ["cmp/loop-2/a.pcap"],
    ),
    ({"stop": [{"type": "stop_namespace_capture"}]}, "namespace_rows", {}, []),
]


@pytest.mark.parametrize("error", ["", "disk full"])
@pytest.mark.parametrize(("md", "listed", "extra", "fetched"), STOP_FORMS)
def test_stop_collects_and_converts_a_capture_of_an_earlier_loop(
    tmp_path, monkeypatch, md, listed, extra, fetched, error
):
    if error:
        extra = {**extra, "state": "failed", "error": error}
    started = _row(tmp_path, "1", "cmp/loop-2/a.pcap", **extra)
    component = _modern(tmp_path, md, **{listed: [started]})
    component.config.transfer_poll_interval = 0.001
    cmd = (component.config.stop or component.config.vms[0].stop)[0]
    cmd.capture = (
        StopVMCapture(convert=True)
        if cmd.capture is None
        else cmd.capture.model_copy(update={"convert": True})
    )
    component.base_dir = tmp_path / "cmp" / "loop-3"
    for loop in ("loop-2", "loop-3"):
        (tmp_path / "cmp" / loop).mkdir()
    (tmp_path / "cmp/loop-2/a.pcap").write_bytes(b"x")
    # not of this stop, so it stays as it is
    (tmp_path / "cmp/loop-2/other.pcap").write_bytes(b"x")
    component.mm.file_status = lambda: [{"Tabular": []}]
    converted = _fake_tshark(monkeypatch)

    # a stopped capture is not in the next listing
    monkeypatch.setattr(component, "_running_paths", lambda mm: set())

    # a failed capture is reported after its file is collected
    with pytest.raises(RuntimeError, match=error) if error else nullcontext():
        component.stop()

    calls = component.mm.calls
    assert [c[1] for c in calls if c[0] == "file_get"] == fetched
    assert converted == [str(tmp_path / "cmp/loop-2/a.pcap")]


def test_convert_takes_an_upper_case_extension(tmp_path, monkeypatch):
    component = _component(tmp_path, _convert_md())
    component.mm = ConvertMinimega()
    for name in ("a.PCAPNG", "b.Pcap", "notes.txt"):
        (component.base_dir / name).write_bytes(b"x")
    converted = _fake_tshark(monkeypatch)

    component.stop()

    assert [Path(c).name for c in converted] == ["a.PCAPNG", "b.Pcap"]


def test_bridge_stop_with_none_of_ours_running_is_an_error(tmp_path):
    rows = [_row(tmp_path, "1", "cmp2/a.pcap")]
    md = {"stop": [{"type": "stop_capture", "capture": {"bridge": "phenix"}}]}

    with pytest.raises(RuntimeError, match="no pcap capture of this component"):
        _modern(tmp_path, md, rows).stop()


def test_bridge_stop_with_minimega_3_4_reports_a_failed_capture(tmp_path):
    rows = [
        _row(tmp_path, "1", "cmp/loop-1/a.pcap", state="failed", error="disk full"),
        _row(tmp_path, "2", "cmp/loop-1/b.pcap"),
    ]
    md = {"stop": [{"type": "stop_capture", "capture": {"bridge": "phenix"}}]}
    component = _modern(tmp_path, md, rows)

    with pytest.raises(RuntimeError, match=r"unable to stop .*disk full"):
        component.stop()

    # both are stopped before the error
    assert [c[1] for c in component.mm.calls] == ["1", "2"]


NAMESPACE_START = {
    "type": "start_namespace_capture",
    "capture": {"filename": "all", "vms": ["aa", "bb"], "format": "pcapng"},
}


def test_namespace_capture_leaves_out_mgmt_and_takes_the_options(tmp_path):
    md = {"start": [NAMESPACE_START]}
    component = _modern(tmp_path, md, vlans={"MGMT": 1, "EXP_1": 101, "EXP_2": 102})
    component.experiment.spec.topology.nodes[0].network = {
        "interfaces": [{"vlan": "1"}, {"vlan": "300"}]
    }

    component.start()

    assert component.mm.calls == [
        (
            "capture_pcap_namespace",
            "all.pcapng",
            "format=pcapng vlans=EXP_1,EXP_2,300 vms=aa,bb snaplen=1600",
        )
    ]


def test_namespace_capture_refuses_a_vm_that_does_not_exist(tmp_path):
    component = _modern(tmp_path, _namespace_start(vlans=["A"], vms=["aa", "scda"]))

    with pytest.raises(ValueError, match="node scda does not exist"):
        component.start()

    assert component.mm.calls == []


def test_namespace_capture_has_the_lower_snaplen_limit(tmp_path):
    component = _modern(tmp_path, _namespace_start(vlans=["A"], snaplen=65536))

    with pytest.raises(RuntimeError, match="14 to 65535"):
        component.start()

    assert component.mm.calls == []


@pytest.mark.parametrize(
    ("cap", "names"),
    [
        (
            {},
            [f"exp1-namespace-2026-01-02T03:04:05Z{n}.pcap" for n in ("", "-2", "-3")],
        ),
        # a given name stays, and minimega decides
        ({"filename": "c"}, ["c.pcap"] * 3),
    ],
)
def test_namespace_captures_of_one_second_have_their_own_default_names(
    tmp_path, monkeypatch, cap, names
):
    now = datetime(2026, 1, 2, 3, 4, 5, tzinfo=UTC)
    monkeypatch.setattr(utils, "utc_now", lambda: now)
    md = {"start": _namespace_start(vlans=["A"], **cap)["start"] * 3}
    component = _modern(tmp_path, md)

    component.start()

    assert [c[1] for c in component.mm.calls] == names


def test_a_bridge_named_like_the_experiment_has_its_own_default_name(
    tmp_path, monkeypatch
):
    now = datetime(2026, 1, 2, 3, 4, 5, tzinfo=UTC)
    monkeypatch.setattr(utils, "utc_now", lambda: now)
    md = _namespace_start(vlans=["A"])
    md["start"].append(_bridge_command("start exp1"))
    component = _modern(tmp_path, md)

    component.start()

    namespace, bridge = component.mm.calls
    assert Path(namespace[1]).name != Path(bridge[2]).name


def test_namespace_capture_takes_vlans_bridges_and_a_filter(tmp_path):
    cap = {"vlans": ["EXP_1"], "bridges": ["phenix"], "filter": "udp", "snaplen": 90}
    md = {"start": [{"type": "start_namespace_capture", "capture": cap}]}
    component = _modern(tmp_path, md)

    component.start()

    (call,) = component.mm.calls
    assert call[1].startswith("exp1-namespace-")
    assert call[1].endswith(".pcap")
    assert call[2] == ("format=pcap vlans=EXP_1 bridges=phenix filter='udp' snaplen=90")


def test_namespace_capture_takes_the_vlan_names_that_minimega_takes(tmp_path):
    md = _namespace_start(vlans=["corp/dmz", "a@b", "OT&IT"])
    component = _modern(tmp_path, md)

    component.start()

    (call,) = component.mm.calls
    assert " vlans=corp/dmz,a@b,OT&IT " in call[2]


@pytest.mark.parametrize("kind", ["start", "stop"])
def test_namespace_commands_fail_before_any_command_on_an_old_minimega(tmp_path, kind):
    md = {"start": [{"type": f"{kind}_namespace_capture"}]}
    component = _component(tmp_path, md)

    with pytest.raises(
        RuntimeError, match=rf"{kind}_namespace_capture requires minimega 3\.4\.0"
    ):
        component.start()

    assert component.mm.calls == []


def test_namespace_stop_ends_our_summary_row_and_does_not_wait_for_a_transfer(tmp_path):
    rows = [
        _row(tmp_path, "5", "cmp/loop-1/all.pcapng", bridge=""),
        {"id": "5", "member": "compute1", "bridge": "phenix", "state": "running"},
        _row(tmp_path, "6", "cmp2/x.pcapng", bridge=""),
    ]
    md = {"stop": [{"type": "stop_namespace_capture"}]}
    component = _modern(tmp_path, md, namespace_rows=rows)

    component.stop()

    assert component.mm.calls == [("capture_pcap_delete_namespace", "5")]


def test_namespace_stop_reports_a_failed_capture(tmp_path):
    rows = [_row(tmp_path, "5", "cmp/loop-1/all.pcapng", bridge="")]
    failed = {**rows[0], "state": "failed", "error": "head lost a member"}
    md = {"stop": [{"type": "stop_namespace_capture"}]}
    component = _modern(tmp_path, md, namespace_rows=rows, replies={"5": [failed]})

    with pytest.raises(RuntimeError, match="head lost a member"):
        component.stop()


def test_namespace_stop_reports_a_failure_that_has_no_final_row(tmp_path):
    rows = [
        _row(tmp_path, "5", "cmp/loop-1/a.pcap", state="failed", error="disk full"),
        _row(tmp_path, "6", "cmp/loop-1/b.pcap"),
    ]
    md = {"stop": [{"type": "stop_namespace_capture"}]}
    replies = {"6": [{**rows[1], "state": "stopped"}]}
    component = _modern(tmp_path, md, namespace_rows=rows, replies=replies)

    with pytest.raises(RuntimeError, match="disk full"):
        component.stop()


@pytest.mark.parametrize("state", ["failed", "stalled"])
def test_namespace_stop_warns_for_a_host_that_failed(tmp_path, monkeypatch, state):
    warnings = []
    monkeypatch.setattr("phenix_apps.common.mmcapture.logger.warning", warnings.append)
    row = _row(tmp_path, "5", "cmp/loop-1/a.pcap", bridge="")
    member = {
        "id": "5",
        "member": "compute1",
        "bridge": "phenix",
        "state": state,
        "error": "no mirror left",
    }
    md = {"stop": [{"type": "stop_namespace_capture"}]}
    replies = {"5": [{**row, "state": "stopped"}, member]}

    _modern(tmp_path, md, namespace_rows=[row, member], replies=replies).stop()

    (warning,) = warnings
    assert f"host compute1 bridge phenix: {state}: no mirror left" in warning


def test_namespace_stop_with_nothing_running_is_an_error(tmp_path):
    md = {"stop": [{"type": "stop_namespace_capture"}]}

    with pytest.raises(RuntimeError, match="no namespace capture of this component"):
        _modern(tmp_path, md).stop()


def test_namespace_convert_does_not_wait_for_a_transfer(tmp_path, monkeypatch):
    md = {"stop": [{"type": "stop_namespace_capture", "capture": {"convert": True}}]}
    rows = [_row(tmp_path, "5", "cmp/loop-1/all.pcapng", bridge="")]
    component = _modern(tmp_path, md, namespace_rows=rows)
    run = component.base_dir
    (run / "all.pcapng").write_bytes(b"x")
    component.mm.file_status = lambda: pytest.fail("no transfer to wait for")
    component.mm.capture_pcap_delete_namespace = lambda ident: (
        component.mm.namespace_rows.clear()
    )
    converted = _fake_tshark(monkeypatch)

    component.stop()

    assert converted == [str(run / "all.pcapng")]
    assert (run / "all.pcapng.jsonl").is_file()
    assert component.mm.calls == []


def test_bridge_convert_skips_a_running_namespace_capture(tmp_path, monkeypatch):
    component = _modern(
        tmp_path,
        _convert_md(),
        rows=[_row(tmp_path, "1", "cmp/loop-1/a.pcap")],
        namespace_rows=[_row(tmp_path, "5", "cmp/loop-1/all.pcapng", bridge="")],
    )
    for name in ("a.pcap", "all.pcapng"):
        (component.base_dir / name).write_bytes(b"x")
    component.mm.capture_pcap_delete_id = lambda ident: component.mm.rows.clear()
    converted = _fake_tshark(monkeypatch)

    component.stop()

    assert [Path(c).name for c in converted] == ["a.pcap"]


def test_unstopped_namespace_capture_only_warns(tmp_path, monkeypatch):
    warnings = []
    monkeypatch.setattr("phenix_apps.apps.scorch.mm.mm.logger.warning", warnings.append)

    _component(tmp_path, {"start": [NAMESPACE_START]})._warn_unstopped_captures("start")

    assert len(warnings) == 1
    assert "the namespace" in warnings[0]


def test_namespace_start_alone_is_valid_and_stop_needs_no_block():
    md = {
        "start": [{"type": "start_namespace_capture"}],
        "stop": [{"type": "stop_namespace_capture"}],
    }
    config = parse_metadata(MMMetadata, md, "m")

    assert config.start[0].capture.vlans is None
    assert config.stop[0].capture.convert is False


@pytest.mark.parametrize(
    ("cap", "field"),
    [
        ({"vlans": []}, "vlans"),
        ({"vlans": ["a b"]}, "vlans"),
        ({"vlans": ["a,b"]}, "vlans"),
        ({"vms": ["x;y"]}, "vms"),
        ({"bridges": ["a" * 16]}, "bridges"),
        ({"filter": "it's"}, "filter"),
        ({"filename": "a/b"}, "filename"),
    ],
)
def test_namespace_capture_values_are_checked(cap, field):
    md = {"start": [{"type": "start_namespace_capture", "capture": cap}]}
    with pytest.raises(ValueError, match=rf"capture\.{field}"):
        parse_metadata(MMMetadata, md, "m")


@pytest.mark.parametrize("hostname", ["a", "all"])
def test_vm_stop_with_minimega_3_4_reports_a_failed_capture(tmp_path, hostname):
    md = {"vms": [{"hostname": hostname, "stop": [{"type": "stop_capture"}]}]}
    # on another host, and the answer to the delete has no rows
    failed = _row(tmp_path, "1", "cmp/loop-1/a.pcap", state="failed", error="no disk")
    failed |= {"interface": "a:0", "host": "compute1"}
    component = _modern(tmp_path, md, [failed])

    with pytest.raises(RuntimeError, match=r"unable to stop .* on vm .*no disk"):
        component.stop()


@pytest.mark.parametrize(
    ("hostname", "interface", "taken"),
    [
        ("web", None, ["web:0", "web:1"]),
        ("web", 0, ["web:0"]),
        ("all", None, ["web:0", "web:1", "db:0"]),
        ("all", 0, ["web:0", "db:0"]),
    ],
)
def test_vm_stop_takes_only_the_captures_of_its_target(
    tmp_path, hostname, interface, taken
):
    # a failed capture that is not of the target does not fail the stop
    rows = [
        _row(
            tmp_path,
            str(i),
            f"cmp/loop-1/{name}.pcap",
            interface=name,
            host="compute1",
            state="running" if name in taken else "failed",
        )
        for i, name in enumerate(["web:0", "web:1", "db:0"])
    ]
    rows.append(_row(tmp_path, "9", "cmp/loop-1/bridge.pcap", state="failed"))
    stop = {"type": "stop_capture", "capture": {"interface": interface}}
    md = {"vms": [{"hostname": hostname, "stop": [stop]}]}
    component = _modern(tmp_path, md, rows)

    component.stop()

    assert component.mm.calls == [
        ("capture_pcap_delete_vm", hostname, interface),
        *(("file_get", f"cmp/loop-1/{name}.pcap") for name in taken),
    ]


@pytest.mark.parametrize("state", ["running", "failed"])
def test_a_file_that_cannot_be_copied_does_not_keep_the_others(
    tmp_path, monkeypatch, state
):
    rows = [
        _row(tmp_path, str(i), f"cmp/loop-1/{i}.pcap", interface=f"a:{i}", host="c1")
        for i in range(3)
    ]
    rows[0] |= {"state": state, "error": "tap removed"}
    stop = {"type": "stop_capture", "capture": {"convert": True}}
    md = {"vms": [{"hostname": "a", "stop": [stop]}]}
    component = _modern(tmp_path, md, rows)
    asked = []

    def file_get(path):
        asked.append(path)
        if not path.endswith("2.pcap"):
            raise RuntimeError("file not found")

    component.mm.file_get = file_get
    monkeypatch.setattr(component, "_convert", lambda *_: pytest.fail("converted"))

    # minimega's error for the capture says why its file is not there
    error = (
        r"0\.pcap: failed: tap removed"
        if state == "failed"
        else r"0\.pcap: file not found; .*1\.pcap: file not found$"
    )
    with pytest.raises(RuntimeError, match=error):
        component.stop()

    assert asked == [f"cmp/loop-1/{i}.pcap" for i in range(3)]
