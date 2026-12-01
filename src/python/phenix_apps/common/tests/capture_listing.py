"""The capture listings of minimega 3.4.0, for tests that fake minimega."""

from collections.abc import Iterable
from typing import Any, Final

# The node that a fake minimega runs on.
HEAD: Final[str] = "head"

# captureHeader of minimega's cmd/minimega/capture.go
CAPTURE_HEADER: Final[list[str]] = (
    "bridge type interface mode compress id state format snaplen filter packets "
    "bytes kdrops size start error path"
).split()

# nsCaptureHeader of minimega's cmd/minimega/capture_namespace.go
NAMESPACE_HEADER: Final[list[str]] = (
    "id member bridge state ports packets bytes kdrops pdrops qdrops lost late lag "
    "skew size path vlans filter start error"
).split()


def listing(rows: Iterable[dict[str, str]], header: list[str]) -> list[dict[str, Any]]:
    """minimega's answer with these rows: one response for each `host`."""

    hosts: dict[str, list[list[str]]] = {HEAD: []}
    for row in rows:
        cells = [row.get(column, "") for column in header]
        hosts.setdefault(row.get("host", HEAD), []).append(cells)

    return [
        {"Host": host, "Response": "", "Error": "", "Header": header, "Tabular": cells}
        for host, cells in hosts.items()
    ]


def answer(text: str = "") -> list[dict[str, Any]]:
    """minimega's answer with no rows, as for `capture pcap delete`."""

    return [
        {"Host": HEAD, "Response": text, "Error": "", "Header": None, "Tabular": None}
    ]
