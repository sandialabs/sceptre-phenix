#!/usr/bin/env python3
"""Check the agent files (skills/ and AGENTS.md) for what no other hook checks.

1. Each link from a skill file (Markdown or YAML) to the published user
   documentation names a page, and a heading on that page, that docs/content/
   has. An installed skill cannot read this repository, so it links to the
   published pages, and a renamed page or heading breaks the link with no
   error. Each SKILL.md has at least one such link.
2. The frontmatter of each SKILL.md has no XML tag, such as <name>.
3. The root AGENTS.md and each AGENTS.md below it stay, together, under the
   size at which an agent stops reading instruction files.
4. The Claude Code plugin (.claude-plugin/marketplace.json) lists each skill
   directory, and no directory that is not a skill. Its source is not the
   repository root.

Usage: scripts/check-agent-docs.py  (from any directory; takes no arguments)
"""

import json
import pathlib
import re
import subprocess
import sys
import unicodedata

ROOT = pathlib.Path(__file__).resolve().parent.parent
SITE_URL = "https://phenix.sceptre.dev/"
DOCS_VERSION = "latest"  # the site has the pages only below this directory
DOCS_DIR = ROOT / "docs" / "content"
# The files that .github/workflows/docs.yml publishes at the root of the site.
SITE_ROOT_FILES = ("llms.txt", "swagger.html")
# The docs build writes these files, so docs/content/ has no source for them.
GENERATED = ("llms.txt", "llms-full.txt")
SKILL_FILE_SUFFIXES = (".md", ".yaml", ".yml")
# Codex reads at most 32 KiB of AGENTS.md files, from the root to the working
# directory (its project_doc_max_bytes default), and drops the rest.
AGENTS_MAX_BYTES = 32 * 1024

# A URL ends at an HTML tag, but can have one of the placeholders of the
# skills. Add a new placeholder here, or its URL is cut at the `<`.
URL_RE = re.compile(re.escape(SITE_URL) + r"(?:<page>|<command>|[^\s)<>\]\"'`])*")
FRONTMATTER_RE = re.compile(r"^---[ \t]*$", re.MULTILINE)
XML_TAG_RE = re.compile(r"</?[A-Za-z][^<>]*>")
HEADING_RE = re.compile(r"^#{1,6}(.*?)\s*#*\s*$")
HEADING_ID_RE = re.compile(r"\{:?\s*#([\w-]+)[^}]*\}\s*$")
# Three or more backticks later in the line make it a code span, not a fence.
FENCE_RE = re.compile(r"^\s*(`{3,}(?!.*`{3})|~{3,})(.*)$")
# A code span (group 1), or an HTML tag or comment.
CODE_OR_TAG_RE = re.compile(r"((`+).*?\2)|</?[a-zA-Z][\w-]*(?:\s[^<>]*)?/?>|<!--.*?-->")


def slugify(heading):
    """Return the anchor that the docs build (Python-Markdown toc) gives a heading."""
    text = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", heading)  # links keep their text
    text = CODE_OR_TAG_RE.sub(r"\1", text)  # <id> in a code span is text, not a tag
    text = re.sub(r"[`*]", "", text)
    text = unicodedata.normalize("NFKD", text).encode("ascii", "ignore").decode("ascii")
    text = re.sub(r"[^\w\s-]", "", text).strip().lower()
    return re.sub(r"[-\s]+", "-", text)


def unique(anchor, taken):
    """Return the anchor with the number that the docs build adds to a duplicate."""
    while anchor in taken or not anchor:
        numbered = re.fullmatch(r"(.*)_([0-9]+)", anchor)
        base, count = (numbered.group(1), int(numbered.group(2))) if numbered else (anchor, 0)
        anchor = f"{base}_{count + 1}"
    return anchor


def anchors(page):
    """Return the heading anchors of a docs page, as the docs build numbers duplicates.

    It reads only the `#` headings that start in the first column, so it does not
    find a heading inside an admonition, or one that is underlined. It keeps the
    underscores of `_emphasis_` in a heading, which the docs build removes. It
    reads an attribute list only when the `#id` comes first in it.
    """
    found = set()
    headings = []  # the ones with no explicit id
    fence = None  # the marker that opened the code block that the line is in
    for line in page.read_text(encoding="utf-8").splitlines():
        match = FENCE_RE.match(line)
        if match:
            marker, rest = match.groups()
            if fence is None:
                fence = marker
            elif marker == fence and not rest.strip():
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
        else:
            headings.append(heading)
    # The docs build knows each explicit id before it gives a heading its own.
    for heading in headings:
        found.add(unique(slugify(heading), found))
    return found


def docs_page(path):
    """Return the docs source file of a published path, or None."""
    path = re.sub(r"(^|/)index\.md$", "", path.strip("/"))  # the Markdown copy of a page
    if path.split("/")[-1] == "index":  # an index page has the URL of its directory
        return None
    names = (f"{path}.md", f"{path}/index.md", f"{path}/README.md") if path else ("index.md",)
    candidates = [DOCS_DIR / name for name in names]
    return next((c for c in candidates if c.is_file()), None)


def check_skill_links():
    problems = []
    for source in sorted((ROOT / "skills").rglob("*")):
        if source.suffix not in SKILL_FILE_SUFFIXES or not source.is_file():
            continue
        name = source.relative_to(ROOT)
        text = source.read_text(encoding="utf-8", errors="replace")
        has_docs_link = False
        for url in sorted(set(URL_RE.findall(text))):
            url = url.rstrip(".,;:!?*_~")
            if "<" in url:  # a pattern such as .../cli/<command>/, not a link
                continue
            path, _, fragment = url[len(SITE_URL):].partition("#")
            version, _, path = path.partition("?")[0].partition("/")
            if version != DOCS_VERSION:
                if version and (path or version not in SITE_ROOT_FILES):
                    problems.append(f"{name}: {url}: the site has pages only below {SITE_URL}{DOCS_VERSION}/")
                continue
            has_docs_link = True
            if path in GENERATED:
                continue
            page = docs_page(path)
            if page is None:
                problems.append(f"{name}: {url}: docs/content/ has no page for this URL")
            elif fragment and fragment not in anchors(page):
                problems.append(f"{name}: {url}: {page.relative_to(ROOT)} has no heading with the anchor #{fragment}")
        if source.name == "SKILL.md" and not has_docs_link:
            problems.append(f"{name}: no link to a page below {SITE_URL}{DOCS_VERSION}/")
    return problems


def check_skill_frontmatter():
    problems = []
    for source in sorted((ROOT / "skills").glob("*/SKILL.md")):
        text = source.read_text(encoding="utf-8", errors="replace")
        parts = FRONTMATTER_RE.split(text, maxsplit=2)
        for tag in XML_TAG_RE.findall(parts[1]) if len(parts) == 3 else []:
            problems.append(
                f"{source.relative_to(ROOT)}: {tag} in the frontmatter: claude.ai and the Claude API "
                "refuse a skill with an XML tag in its name or description"
            )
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
        at_root = [
            plugin.get("name")
            for plugin in plugins
            # A source that is not a path, such as another repository, is an object.
            if isinstance(plugin.get("source", "."), str)
            and pathlib.PurePosixPath(plugin.get("source", ".")) == pathlib.PurePosixPath(".")
        ]
    except (OSError, ValueError, LookupError, TypeError, AttributeError) as error:
        return [f"{name}: cannot read the `skills` list of each plugin: {error!r}"]
    found = {pathlib.PurePosixPath("skills") / path.parent.name for path in (ROOT / "skills").glob("*/SKILL.md")}
    problems = [f"{name}: the skill {skill} is not in a `skills` list" for skill in sorted(found - listed)]
    problems += [f"{name}: {skill} is in a `skills` list, and has no SKILL.md" for skill in sorted(listed - found)]
    problems += [
        f"{name}: the `source` of the plugin {plugin} is the repository root, "
        "so an install copies the whole repository"
        for plugin in at_root
    ]
    return problems


def main():
    problems = check_skill_links() + check_skill_frontmatter() + check_agents_size() + check_plugin_skills()
    for problem in problems:
        print(problem, file=sys.stderr)
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main())
