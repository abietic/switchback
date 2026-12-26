"""Offline checks for Switchback Markdown, project skills and documentation examples."""

import argparse
from collections import defaultdict
import json
from pathlib import Path, PurePosixPath
import posixpath
import re
import subprocess
import sys
from urllib.parse import unquote, urlsplit


INDEX = "docs/README.md"
BLOB = "https://github.com/abietic/switchback/blob/"
ARCHIVES = ("docs/history/", "docs/research/")
DOC_PATH = re.compile(r"`((?:docs/|\.agents/skills/)[\w./-]+\.md)`")
SKILL = re.compile(r"\.agents/skills/([^/]+)/SKILL\.md")
# Inline destinations, optionally in angle brackets or followed by a title.
LINK = re.compile(r'\]\(\s*(?:<([^>\n]+)>|((?:[^\s()]|\([^\s()]*\))+))(?:\s+"[^"]*")?\s*\)')
FENCE = re.compile(r"^ {0,3}(`{3,}|~{3,})(.*)$")
HEADING = re.compile(r"^ {0,3}(#{1,6})\s+(.+)$")
SHELLS = {"sh": "sh", "bash": "bash", "shell": "bash"}
GUIDES = (
    "docs/guides/", "docs/runbooks/", "docs/operations/", "docs/contributing/",
    "docs/tooling/", ".agents/skills/",
)
ROOT_GUIDES = {"README.md", "AGENTS.md", "docs/agent-navigation.md", "docs/ci.md"}


def slug(title):
    title = re.sub(r"\s+#+\s*$", "", title).lower()
    return re.sub(r"[^\w -]", "", title).replace(" ", "-")


def sections(text, *, first_line=1):
    """Read prose one line at a time and each fenced example as a whole."""
    fence = ""
    for n, line in enumerate(text.splitlines(), first_line):
        marker = FENCE.match(line)
        if not fence:
            if marker:
                fence, lang = marker.groups()
                indent = marker.start(1)
                start, body = n, []
            else:
                yield n, line, None
        elif marker and marker[1].startswith(fence) and not marker[2].strip():
            yield start, "\n".join(body) + "\n", lang.strip()
            fence = ""
        else:
            # Markdown removes up to the opening fence's indentation per line.
            if indent:
                spaces = len(line) - len(line.lstrip(" "))
                line = line[min(spaces, indent):]
            body.append(line)
    if fence:
        raise ValueError(f"unclosed code fence at line {start}")


def checked_sections(text):
    for n, body, lang in sections(text):
        yield n, body, lang
        if lang in ("markdown", "md"):
            # A copyable Goal may contain a command. Keep its headings and
            # links out of the surrounding document.
            for line, code, kind in sections(body, first_line=n + 1):
                if kind in SHELLS or kind == "json":
                    yield line, code, kind


def example_error(lang, body):
    if lang == "json":
        try:
            json.loads(body)
        except json.JSONDecodeError as exc:
            return f"invalid JSON: {exc}"
    if lang in SHELLS:
        # Parse stdin only. Do not source user startup files or run examples.
        result = subprocess.run(
            [SHELLS[lang], "-n"], input=body, text=True, capture_output=True, env={},
        )
        if result.returncode:
            return "invalid shell example: " + result.stderr.strip().split("\n")[0]


def make_errors(file, body, lang, targets):
    # Only these pages assume the root Makefile. Spikes have their own targets.
    if not (file in ROOT_GUIDES or file.startswith(GUIDES)
            or file.endswith(("-operations.md", "-manual-acceptance.md", "-manual-capability-acceptance.md"))):
        return
    commands = body.replace("\\\n", " ").splitlines() if lang else re.findall(r"`(make [^`]+)`", body)
    for command in commands:
        words = command.split()
        if words[:1] != ["make"]:
            continue
        for name in words[1:]:
            if name in ("-n", "--dry-run", "-s", "--silent") or re.match(r"^\w+=", name):
                continue
            # Stop for another makefile (-C/-f), shell operators or computed targets.
            if not re.fullmatch("[a-z][a-z0-9-]*", name):
                break
            if name not in targets:
                yield f"unknown make target {name}"


def reachable(edges, start):
    found = {start}
    pending = [start]
    while pending:
        for target in edges.get(pending.pop(), ()):
            if target not in found:
                found.add(target)
                pending.append(target)
    return found


def table_width(line):
    """GFM splits pipe-delimited cells even inside backticks unless the pipe is escaped."""
    row = line.strip()
    if row.startswith("|") and row.endswith("|"):
        return row.replace("\\\\", "").replace("\\|", "").count("|") - 1
    return 0


def skill_errors(name, text):
    parts = text.split("\n---\n", 1)
    if not text.startswith("---\n") or len(parts) != 2:
        return ["missing skill front matter"]
    fields = dict(re.findall(r"^(name|description):[ \t]*(.*)$", parts[0], re.M))
    errors = []
    if fields.get("name") != name:
        errors.append("skill name differs from directory")
    if not fields.get("description", "").strip() or not parts[1].strip():
        errors.append("empty skill description or instructions")
    return errors


def check(files, pages, makefile, history=False):
    # A rule can share its recipe across several literal targets.
    rules = re.findall(r"^([a-z][a-z0-9-]*(?:[ \t]+[a-z][a-z0-9-]*)*)[ \t]*:(?!=)", makefile, re.M)
    targets = {name for rule in rules for name in rule.split()}
    destinations = set(files)
    for file in files:
        destinations.update(str(parent) for parent in PurePosixPath(file).parents)
    headings = defaultdict(set)
    edges = defaultdict(set)
    errors, local, pins = [], [], set()
    if INDEX not in pages:
        errors.append("missing " + INDEX)
    for file, text in pages.items():
        skill = SKILL.fullmatch(file)
        if skill:
            errors.extend(f"{file}: {error}" for error in skill_errors(skill[1], text))
        if file.startswith(ARCHIVES) and "REQUIRED SUB-SKILL:" in text:
            errors.append(f"{file}: an archived instruction still requires a skill")
        h1 = 0
        columns = 0
        try:
            for n, line, lang in checked_sections(text):
                origin = f"{file}:{n}"
                width = table_width(line) if lang is None else 0
                if columns and width and width != columns:
                    errors.append(f"{origin}: expected {columns} table cells, found {width}")
                else:
                    columns = width
                if lang is not None:
                    error = example_error(lang, line)
                    if error:
                        errors.append(f"{origin}: {error}")
                    if lang not in SHELLS:
                        continue
                errors.extend(f"{origin}: {err}" for err in make_errors(file, line, lang, targets))
                if lang is not None:
                    continue
                headings[file].update(re.findall(r"""<a\s+(?:id|name)=["']([^"']+)["']""", line))
                title = HEADING.match(line)
                if title:
                    h1 += title[1] == "#"
                    base = anchor = slug(title[2])
                    index = 0
                    while anchor in headings[file]:
                        index += 1
                        anchor = f"{base}-{index}"
                    headings[file].add(anchor)
                for path in DOC_PATH.findall(line):
                    if path not in destinations:
                        errors.append(f"{origin}: missing {path}")
                for match in LINK.finditer(re.sub(r"`[^`]*`", "", line)):
                    href = match[1] or match[2]
                    url = urlsplit(href)
                    if href.startswith(BLOB):
                        ref, _, path = url.path.split("/blob/", 1)[1].partition("/")
                        path = unquote(path)
                        if any(char in path for char in "\r\n\0"):
                            errors.append(f"{origin}: invalid historical path")
                            continue
                        if re.fullmatch("[0-9a-f]{40}", ref) and path:
                            pins.add(ref + ":" + path)
                        elif file.startswith(ARCHIVES):
                            errors.append(f"{origin}: history link needs a full commit ID: {href}")
                    if url.scheme or url.netloc:
                        continue
                    target = file
                    if url.path:
                        target = posixpath.normpath(posixpath.join(posixpath.dirname(file), unquote(url.path)))
                    local.append((origin, target, unquote(url.fragment)))
                    if target in pages:
                        edges[file].add(target)
        except ValueError as exc:
            errors.append(f"{file}: {exc}")
        if (file.startswith("docs/") or skill) and h1 != 1:
            errors.append(f"{file}: expected one H1, found {h1}")

    for origin, path, fragment in local:
        if path not in destinations:
            errors.append(f"{origin}: missing {path}")
        elif fragment and path in pages and fragment not in headings[path]:
            errors.append(f"{origin}: missing anchor {path}#{fragment}")
    required = {p for p in pages if p.startswith("docs/") or SKILL.fullmatch(p)}
    for orphan in sorted(required - reachable(edges, INDEX)):
        errors.append(f"{orphan}: unreachable from {INDEX}")
    if INDEX not in reachable(edges, "README.md"):
        errors.append(f"README.md: no path to {INDEX}")
    if history and pins:
        objects = sorted(pins)
        types = subprocess.check_output(
            ["git", "cat-file", "--batch-check=%(objecttype)"],
            text=True, input="\n".join(objects) + "\n",
        ).splitlines()
        if len(types) != len(objects):
            errors.append("incomplete Git history check")
        missing = [obj for obj, kind in zip(objects, types) if kind != "blob"]
        if missing and subprocess.check_output(
            ["git", "rev-parse", "--is-shallow-repository"], text=True
        ).strip() == "true":
            errors.append(f"shallow clone: {len(missing)} missing historical files. "
                          "See docs/ci.md to fetch history or use make docs-check for current files.")
        else:
            errors.extend(f"missing historical file {obj}" for obj in missing)
    return errors, len(local), len(pins)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--history", action="store_true", help="verify pinned sources against local Git history")
    args = parser.parse_args()
    names = subprocess.check_output(["git", "ls-files", "-co", "--exclude-standard", "-z"], text=True)
    files = {name for name in names.split("\0") if name and not Path(name).is_symlink() and Path(name).is_file()}
    pages = {p: Path(p).read_text(encoding="utf-8") for p in sorted(files) if p.endswith(".md")}
    errors, links, pins = check(files, pages, Path("Makefile").read_text(encoding="utf-8"), args.history)
    print(f"{len(pages)} Markdown files, {links} local links, {pins} pinned sources"
          f" ({'checked' if args.history else 'not resolved'}), {len(errors)} errors")
    for error in errors:
        print(error, file=sys.stderr)
    return int(bool(errors))


if __name__ == "__main__":
    sys.exit(main())
