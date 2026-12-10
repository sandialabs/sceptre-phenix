#!/usr/bin/env python3
"""Check the agent files (skills/ and AGENTS.md) for what no other hook checks.

1. Each link from a skill to the published user documentation names a page,
   and a heading on that page, that docs/content/ has. An installed skill
   cannot read this repository, so it links to the published pages, and a
   renamed page or heading breaks the link with no error.
2. The root AGENTS.md and each AGENTS.md below it stay, together, under the
   size at which an agent stops reading instruction files.
3. The Claude Code plugin (.claude-plugin/marketplace.json) lists each skill
   directory, and no directory that is not a skill.

Usage: scripts/check-agent-docs.py  (from any directory; takes no arguments)
"""

import json
import pathlib
import re
import subprocess
import sys
import unicodedata

ROOT = pathlib.Path(__file__).resolve().parent.parent
DOCS_URL = "https://phenix.sceptre.dev/latest/"
DOCS_DIR = ROOT / "docs" / "content"
# Codex reads at most 32 KiB of AGENTS.md files, from the root to the working
# directory (its project_doc_max_bytes default), and drops the rest.
AGENTS_MAX_BYTES = 32 * 1024

URL_RE = re.compile(re.escape(DOCS_URL) + r"[^\s)>\]\"'`]*")
HEADING_RE = re.compile(r"^#{1,6}\s+(.*?)\s*#*\s*$")
HEADING_ID_RE = re.compile(r"\{:?\s*#([\w-]+)[^}]*\}\s*$")
FENCE_RE = re.compile(r"^\s*(`{3,}|~{3,})")


def slugify(heading):
    """Return the anchor that the docs build (Python-Markdown toc) gives a heading."""
    text = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", heading)  # links keep their text
    text = re.sub(r"[`*]", "", text)
    text = unicodedata.normalize("NFKD", text).encode("ascii", "ignore").decode("ascii")
    text = re.sub(r"[^\w\s-]", "", text).strip().lower()
    return re.sub(r"[-\s]+", "-", text)


def anchors(page):
    """Return the heading anchors of a docs page, as the docs build numbers duplicates.

    It reads only the `#` headings that start in the first column, so it does not
    find a heading inside an admonition, or one that is underlined.
    """
    found = set()
    fence = None  # the marker that opened the code block that the line is in
    for line in page.read_text(encoding="utf-8").splitlines():
        marker = FENCE_RE.match(line)
        if marker:
            marker = marker.group(1)
            if fence is None:
                fence = marker
            elif marker[0] == fence[0] and len(marker) >= len(fence):
                fence = None
            continue
        if fence:
            continue
        match = HEADING_RE.match(line)
        if not match:
            continue
        heading = match.group(1)
        explicit = HEADING_ID_RE.search(heading)
        if explicit:
            found.add(explicit.group(1))
            continue
        anchor = slugify(heading)
        unique, count = anchor, 0
        while unique in found:
            count += 1
            unique = f"{anchor}_{count}"
        found.add(unique)
    return found


def docs_page(path):
    """Return the docs source file of a published path, or None."""
    path = path.strip("/")
    candidates = [DOCS_DIR / "index.md"] if not path else [DOCS_DIR / f"{path}.md", DOCS_DIR / path / "index.md"]
    return next((c for c in candidates if c.is_file()), None)


def check_skill_links():
    problems = []
    for source in sorted((ROOT / "skills").rglob("*.md")):
        text = source.read_text(encoding="utf-8")
        for url in sorted(set(URL_RE.findall(text))):
            url = url.rstrip(".,;:")
            if "<" in url:  # a pattern such as .../cli/<command>/, not a link
                continue
            path, _, fragment = url[len(DOCS_URL):].partition("#")
            page = docs_page(path)
            name = source.relative_to(ROOT)
            if page is None:
                problems.append(f"{name}: {url}: docs/content/ has no page for this URL")
            elif fragment and fragment not in anchors(page):
                problems.append(f"{name}: {url}: {page.relative_to(ROOT)} has no heading with the anchor #{fragment}")
    return problems


def check_agents_size():
    # The tracked files and the new ones, without the ignored ones (node_modules).
    listed = subprocess.run(
        ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", "AGENTS.md", "*/AGENTS.md"],
        cwd=ROOT, check=True, capture_output=True, text=True,
    ).stdout.split("\0")
    sizes = {
        pathlib.PurePosixPath(name): (ROOT / name).stat().st_size
        for name in listed
        if name and (ROOT / name).is_file()  # git still lists a file that was deleted
    }
    problems = []
    for name in sorted(sizes):
        # An agent that works in the directory of this file reads it and each AGENTS.md above it.
        chain = [other for other in sizes if other.parent == name.parent or other.parent in name.parent.parents]
        total = sum(sizes[other] for other in chain)
        if total > AGENTS_MAX_BYTES:
            files = ", ".join(str(other) for other in sorted(chain))
            problems.append(
                f"{name}: {total} bytes with the AGENTS.md files above it ({files}), "
                f"over the {AGENTS_MAX_BYTES} bytes that an agent reads"
            )
    return problems


def check_plugin_skills():
    manifest = ROOT / ".claude-plugin" / "marketplace.json"
    name = manifest.relative_to(ROOT)
    try:
        plugins = json.loads(manifest.read_text(encoding="utf-8"))["plugins"]
        # A skill path is relative to the `source` directory of its plugin.
        listed = {
            pathlib.PurePosixPath(plugin.get("source", ".")) / skill
            for plugin in plugins
            for skill in plugin.get("skills", [])
        }
    except (OSError, ValueError, LookupError, TypeError, AttributeError) as error:
        return [f"{name}: cannot read the `skills` list of each plugin: {error!r}"]
    found = {pathlib.PurePosixPath("skills") / path.parent.name for path in (ROOT / "skills").glob("*/SKILL.md")}
    problems = [f"{name}: the skill {skill} is not in a `skills` list" for skill in sorted(found - listed)]
    problems += [f"{name}: {skill} is in a `skills` list, and has no SKILL.md" for skill in sorted(listed - found)]
    return problems


def main():
    problems = check_skill_links() + check_agents_size() + check_plugin_skills()
    for problem in problems:
        print(problem, file=sys.stderr)
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main())
