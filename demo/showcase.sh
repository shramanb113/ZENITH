#!/usr/bin/env bash
# ZENITH showcase: a two-minute tour on real files with the real binary.
#
#   ZENITH=./zenith ./demo/showcase.sh          # as fast as it runs
#   DEMO_PACE=1 ZENITH=./zenith ./demo/showcase.sh   # paced for a screen recording
#
# Optional: ZENITH_MCP=./zenith-mcp (agent step), PYTHON=python (retrieval step).
# Everything happens in a temporary directory that is deleted at the end.
set -euo pipefail

Z="${ZENITH:-zenith}"
MCP="${ZENITH_MCP:-}"
PY="${PYTHON:-python}"
PACE="${DEMO_PACE:-0}"

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
DOCS="$WORK/notes"
DB="$WORK/index/notes.db"
mkdir -p "$DOCS/ops" "$DOCS/people" "$WORK/index"

pause() { [ "$PACE" = "1" ] && sleep "${1:-1.5}" || true; }
say() {
	printf '\n\033[1;36m━━ %s\033[0m\n' "$1"
	pause 1
}
# run prints the command the way a person would type it (short names), runs the
# real one, and pauses so a recording has time to be read.
run() {
	local shown="$*"
	shown="${shown//"$Z"/zenith}"
	if [ -n "$MCP" ]; then shown="${shown//"$MCP"/zenith-mcp}"; fi
	shown="${shown//"$DB"/notes.db}"
	shown="${shown//"$DOCS"/notes}"
	printf '\033[2m$ %s\033[0m\n' "$shown"
	pause 0.8
	"$@"
	pause 2
}
# Search and keep only the result lines, so the story stays readable.
ZF=(--db "$DB")

cat >"$DOCS/ops/kubernetes.md" <<'EOF'
Kubernetes orchestrates containers across a cluster of machines. Operators
extend it so that stateful software can manage itself: backups, upgrades and
failover happen without a human at the keyboard.
EOF
cat >"$DOCS/ops/postgres.md" <<'EOF'
PostgreSQL is a relational database with strong transaction guarantees.
Point-in-time recovery lets you rewind to the second before a bad deploy.
EOF
cat >"$DOCS/ops/car-care.md" <<'EOF'
The automobile engine needs fresh oil every few thousand miles. A worn belt
or a low coolant level is the usual reason a motor overheats on long trips.
EOF
cat >"$DOCS/ops/refunds.md" <<'EOF'
Refund policy: customers may return items within thirty days for a full
refund to the original payment method. Opened software is not refundable.
EOF
cat >"$DOCS/people/accounting.md" <<'EOF'
Contact Smith in accounting about the quarterly invoice. Smith approves every
purchase order above five thousand dollars.
EOF
cat >"$DOCS/people/onboarding.md" <<'EOF'
New hires get a laptop on day one and access to the wiki by lunch. The buddy
programme pairs everyone with a teammate for their first month.
EOF

say "1. Point ZENITH at a folder. No server, no API key, no config."
run "$Z" index "$DOCS" "${ZF[@]}"

say "2. Typos are fine"
run "$Z" search "kubernetse clustr" "${ZF[@]}" -n 1

say "3. So are names that sound alike"
run "$Z" search "Smyth invoice" "${ZF[@]}" -n 1

say "4. Meaning, not just words: the answer shares nothing with the question"
run "$Z" search "how do I look after my vehicle" "${ZF[@]}" -n 1

say "5. And it knows when it does not know"
run "$Z" search "best pizza recipe" "${ZF[@]}"

say "6. Is the index telling the truth? Delete a file and ask."
run rm "$DOCS/ops/postgres.md"
run "$Z" status "${ZF[@]}"

say "7. One command brings the index back in line with the disk"
run "$Z" prune "${ZF[@]}"
run "$Z" status "${ZF[@]}"

say "8. Re-indexing is idempotent: nothing to do means nothing is done"
run "$Z" index "$DOCS" "${ZF[@]}"

if command -v "$PY" >/dev/null 2>&1 && "$PY" -c "import zenith" >/dev/null 2>&1; then
	say "9. For AI apps: prompt-ready context with citations, from Python"
	pause 1
	DOCS="$DOCS" "$PY" - <<'EOF'
import os, zenith
db = zenith.open(":memory:", bm25_only=True)
for root, _, files in os.walk(os.environ["DOCS"]):
    for f in files:
        p = os.path.join(root, f)
        db.add(p, open(p, encoding="utf-8").read())
r = db.retrieve("what is the refund window?", max_tokens=120)
print(r["context"])
print()
for c in r["citations"]:
    print(f'  [{c["n"]}] {os.path.basename(c["id"])}')
EOF
	pause 3
fi

if [ -n "$MCP" ]; then
	say "10. For agents: one command wires ZENITH into Claude Code, Cursor and Codex"
	mkdir -p "$WORK/project"
	(cd "$WORK/project" && run "$MCP" install --client claude-code && printf '\033[2m$ cat .mcp.json\033[0m\n' && cat .mcp.json)
	pause 3
fi

printf '\n\033[1;32m✓ done.\033[0m  One index that survives power loss, converges to your files, and speaks to every language and agent.\n\n'
