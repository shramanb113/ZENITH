"""Fails a pull request whose description does not follow the template.

Usage: check_pr_body.py TEMPLATE, with the description in $PR_BODY.
"""
import os
import re
import sys

ITEM = re.compile(r"^\s*[-*] \[([ xX])\]\s*(.*)$")


def _lines(text):
    return re.sub(r"<!--.*?-->", "", text.replace("\r\n", "\n"), flags=re.S).split("\n")


def _sections(lines):
    """Heading -> the written lines under it, checklist lines left out."""
    out, current = {}, None
    for line in lines:
        if line.startswith("## "):
            current = line[3:].strip().lower()
            out[current] = []
        elif current is not None and line.strip() and not ITEM.match(line):
            out[current].append(line)
    return out


def problems(body, template):
    body_lines, template_lines = _lines(body), _lines(template)
    written = _sections(body_lines)
    found = []
    for heading in _sections(template_lines):
        if heading not in written:
            found.append(f'the "## {heading}" heading is missing')
        elif not written[heading]:
            found.append(f'nothing is written under "## {heading}"')
    ticks = [m.groups() for m in map(ITEM.match, body_lines) if m]
    for match in filter(None, map(ITEM.match, template_lines)):
        item = match.group(2).strip()
        mine = next(((mark, text) for mark, text in ticks if text.startswith(item)), None)
        if mine is None:
            found.append(f'the checklist line "{item}" is missing')
        elif mine[0] == " " and not re.search(r"\bn/a\b\W*\w", mine[1][len(item):], re.I):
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
