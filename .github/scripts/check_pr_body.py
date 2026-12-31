"""Fails a pull request whose description does not follow the template.

Usage: check_pr_body.py TEMPLATE, with the description in $PR_BODY.
"""
import os
import re
import sys

ITEM = re.compile(r"^\s*[-*] \[([ xX])\]\s*(.*)$")


def _lines(text):
    """(line, inside a code block) pairs, comments and code fences left out."""
    fence = None
    for line in re.sub(r"<!--.*?-->", "", text.replace("\r\n", "\n"), flags=re.S).split("\n"):
        mark = re.match(r"\s*(```|~~~)", line)
        if mark and fence in (None, mark.group(1)):
            fence = None if fence else mark.group(1)
        else:
            yield line, fence is not None


def _ticks(lines):
    return [m.groups() for m in (ITEM.match(line) for line, code in lines if not code) if m]


def _sections(lines):
    """Heading -> the written lines under it, checklist lines left out."""
    out, current = {}, None
    for line, code in lines:
        if not code and line.startswith("## "):
            current = line[3:].strip().lower()
            out[current] = []
        elif current is not None and line.strip() and (code or not (line.startswith("#") or ITEM.match(line))):
            out[current].append(line)
    return out


def problems(body, template):
    body_lines, template_lines = list(_lines(body)), list(_lines(template))
    written = _sections(body_lines)
    found = []
    for heading in _sections(template_lines):
        if heading not in written:
            found.append(f'the "## {heading}" heading is missing')
        elif not written[heading]:
            found.append(f'nothing is written under "## {heading}"')
    ticks = _ticks(body_lines)
    for _, item in _ticks(template_lines):
        item = item.strip()
        mine = next(((mark, text) for mark, text in ticks if text.startswith(item)), None)
        if mine is None:
            found.append(f'the checklist line "{item}" is missing')
        elif mine[0] == " " and not re.search(r"\bn/a\b(?!\W*<reason>)\W*\w", mine[1][len(item):], re.I):
            found.append(f'tick "{item}", or end the line with "n/a: <reason>"')
    return found


def main():
    with open(sys.argv[1], encoding="utf-8") as f:
        found = problems(os.environ.get("PR_BODY", ""), f.read())
    for problem in found:
        print(f"::error title=Pull request template::{problem}")
    if found:
        print("Edit the description to follow .github/PULL_REQUEST_TEMPLATE.md; this check runs again when you save.")
        sys.exit(1)


if __name__ == "__main__":
    main()
