"""Unit tests for the protonuke app."""

import subprocess

import pytest
from box import Box

from phenix_apps.apps.protonuke.app import Protonuke

pytestmark = pytest.mark.app_class(cls=Protonuke, name="protonuke", stage="pre-start")


def write_defaults_file(mock_app, tmp_path, args):
    """Run pre_start for one Linux host and return the file for /etc/default."""
    mock_app.startup_dir = tmp_path
    mock_app.extract_all_nodes.return_value = [
        Box(
            hostname="server",
            metadata={"args": args},
            topology={"hardware": {"os_type": "linux"}},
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
    path = write_defaults_file(mock_app, tmp_path, args)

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
    path = write_defaults_file(mock_app, tmp_path, "-serve -http")

    assert path.read_text() == 'PROTONUKE_ARGS="-serve -http"\n'
