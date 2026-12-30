"""Unit tests for the protonuke app."""

import subprocess

import pytest
from box import Box

from phenix_apps.apps.protonuke.app import Protonuke

pytestmark = pytest.mark.app_class(cls=Protonuke, name="protonuke", stage="pre-start")


def write_args_file(mock_app, tmp_path, args, os_type="linux"):
    """Run pre_start for one host and return the file with its arguments."""
    mock_app.startup_dir = tmp_path
    mock_app.extract_all_nodes.return_value = [
        Box(
            hostname="server",
            metadata={"args": args},
            topology={"hardware": {"os_type": os_type}},
        )
    ]

    mock_app.pre_start()

    return tmp_path / "server-protonuke"


@pytest.mark.parametrize(
    "args",
    [
        "-serve -http",
        "-http 192.168.1.254",
        '-level "debug" $HOME `id` \\n it\'s',
        "\\$HOME and a backslash at the end \\",
    ],
)
def test_a_shell_reads_the_args_from_the_defaults_file(mock_app, tmp_path, args):
    """The SysV init script of the image sources the file."""
    path = write_args_file(mock_app, tmp_path, args)

    shown = subprocess.run(
        ["sh", "-c", '. "$1" && printf %s "$PROTONUKE_ARGS"', "sh", str(path)],
        capture_output=True,
        text=True,
        check=False,
    )

    assert shown.returncode == 0, shown.stderr
    assert shown.stdout == args


def test_defaults_file_is_one_double_quoted_assignment(mock_app, tmp_path):
    """The systemd unit of the image reads the same file as an EnvironmentFile."""
    path = write_args_file(mock_app, tmp_path, "-serve -http")

    assert path.read_text() == 'PROTONUKE_ARGS="-serve -http"\n'


@pytest.mark.parametrize(
    ("args", "literal"),
    [
        ("-serve -http", "'-serve -http'"),
        ('-level "debug" $HOME `id`', "'-level \"debug\" $HOME `id`'"),
        ("-name it's", "'-name it''s'"),
    ],
)
def test_windows_script_has_the_args_as_a_literal_string(
    mock_app, tmp_path, args, literal
):
    """PowerShell expands nothing in single quotes, and reads '' as one quote."""
    path = write_args_file(mock_app, tmp_path, args, os_type="windows")

    assert path.read_text().rstrip().endswith(f"-ArgumentList {literal}")
