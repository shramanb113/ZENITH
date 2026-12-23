#!/usr/bin/env bash
# Phase 3, Task 13: confirm the kept settings once on test
# (design/AGENT_RETRIEVAL_PHASE3.md).
#
#   bash bench/scripts/t13_confirm.sh [options] [OUTDIR]     # OUTDIR: D:/gotmp/p3/t13
#
#   --dry-run          print every command, run and write nothing
#   --confirm-test     required for any run that reads a test split
#   --dev              rehearse on the dev splits (SciFact train) instead of test
#   --max-queries N    with --dev only: score the first N queries
#   --only A,B         phases: quality,longfact,books,latency,unans,compare (default: all)
#   --sets A,B         sets: scifact,nfcorpus,restic (default: all)
#
# Run it from the checkout that holds the frozen settings, with a clean tree, on
# an idle machine, with nothing else measuring or compiling. A run that stops can
# be started again: finished reports are kept and not measured twice.

# =============================================================================
# KEPT CHANGES: the only block to edit.
# =============================================================================

# The state everything is compared against, built from its own source with no
# knobs. c452c21 is the Phase 3 baseline in design/EVAL.md: Phase 2's ranking
# with the Phase 3 bench. (EVAL.md's "Phase 2 baseline", c89c86e, is the state
# BEFORE passages and has no -config longfact or -reuse.)
BASE_REF=c452c21

# Configs of the kept configuration and of the baseline. Add rerank to both only
# if Task 9 or 10 made the reranker a default.
CONFIGS=hybrid,retrieve

# One line per kept change:   name | configs | ON flags | OFF flags
#   configs  what the change can affect: retrieve, hybrid,retrieve, or rerank.
#            Its leave-one-out run scores these, so CONFIGS must hold them too.
#   ON       flags of the kept configuration; empty when it is the library default
#   OFF      flags that undo it; empty when leaving ON out is enough
# The kept configuration is every ON together. Leave-one-out for a change is
# every other ON plus this OFF. Flags are split on spaces.
KEPT=(
  "max-per-source|retrieve||-max-per-source -1"
  "relative-floor|retrieve||-relative-floor -1"
  # "sentence-relevance|retrieve|-sentence-relevance 8|"      # if not the default
  # "sentence-relevance|retrieve||-sentence-relevance -1"     # if the default
  # "sentence-trim|retrieve|-sentence-trim 4|"
  # "group|hybrid,retrieve|-group max|"                       # add -group-files if kept
  # "ident-boost|hybrid,retrieve|-ident-boost 1|"
  # "fusion|hybrid,retrieve|-fusion minmax:0.5|"
  # "reranker|rerank|-rerank-depth 10 -rerank-blend 1|"
  # "embedder|hybrid,retrieve|-model ID -window 512|"         # set MODELS_DIR, BOOK_MODEL
)

MODELS_DIR=""   # -models for every run of the kept code; needed by rerank and -model
BOOK_MODEL=""   # ZENITH_MODEL for the kept books run; empty = bundled
WHOLE_REF=1     # 1: restic test with whole files and a 512 window, as reference only (D3)

# Unanswerable questions (bench/cmd/unanswerable): skipped while this source has
# no such command. Its questions come from the dev splits.
UNANS=1
UNANS_CODE=""   # unrelated source files it also asks; empty = this source's internal/

LAT_REPS=3      # latency: repeats of every arm
LAT_LOO=1       # latency: 1 also times the leave-one-out arms

# =============================================================================
# End of the block to edit.
# =============================================================================

set -euo pipefail

usage() { sed -n '2,19p' "$0"; }
die() { echo "t13: $*" >&2; exit 2; }

DRY=0 CONFIRM=0 DEV=0 MAXQ=0 OUT=""
PHASES=quality,longfact,books,latency,unans,compare
SETS=scifact,nfcorpus,restic
while [ $# -gt 0 ]; do
  case $1 in
    --dry-run) DRY=1 ;;
    --confirm-test) CONFIRM=1 ;;
    --dev) DEV=1 ;;
    --max-queries) [ $# -ge 2 ] || die "--max-queries needs a number"; MAXQ=$2; shift ;;
    --only) [ $# -ge 2 ] || die "--only needs a list"; PHASES=$2; shift ;;
    --sets) [ $# -ge 2 ] || die "--sets needs a list"; SETS=$2; shift ;;
    -h|--help) usage; exit 0 ;;
    -*) die "unknown option $1" ;;
    *) [ -z "$OUT" ] || die "one output directory only"; OUT=$1 ;;
  esac
  shift
done
OUT=${OUT:-D:/gotmp/p3/t13}
mixed() { if command -v cygpath >/dev/null 2>&1; then cygpath -am "$1"; else realpath -m "$1"; fi; }
OUT=$(mixed "$OUT")

has() { case ",$1," in *",$2,"*) return 0 ;; esac; return 1; }
for p in ${PHASES//,/ }; do
  has quality,longfact,books,latency,unans,compare "$p" || die "unknown phase $p"
done
for s in ${SETS//,/ }; do has scifact,nfcorpus,restic "$s" || die "unknown set $s"; done
[[ $MAXQ =~ ^[0-9]+$ ]] || die "--max-queries needs a number"
[ "$MAXQ" = 0 ] || [ "$DEV" = 1 ] || die "--max-queries is for --dev: a test run scores every query"

# Phases that read a test split.
if [ $DRY = 0 ] && [ $DEV = 0 ] && [ $CONFIRM = 0 ] && has "$PHASES" quality; then
  die "this run reads the test splits. Freeze the KEPT block, then pass --confirm-test (or use --dev or --dry-run)"
fi

ROOT=$(mixed "$(git -C "$(dirname "$0")" rev-parse --show-toplevel)")
COMMON=$(git -C "$ROOT" rev-parse --path-format=absolute --git-common-dir)
MAIN=$(mixed "$(dirname "$COMMON")")
BEIR=${BEIR:-$MAIN/bench/.cache/beir}
CODE=${CODE:-D:/gotmp/corpus/restic/code}
BOOKS_DIR=${BOOKS_DIR:-$HOME/Downloads}
[ -z "$MODELS_DIR" ] || MODELS_DIR=$(mixed "$MODELS_DIR")

export PATH="/c/msys64/ucrt64/bin:$PATH" CGO_ENABLED=1 PYTHONIOENCODING=utf-8
export TMP='D:\gotmp' TEMP='D:\gotmp' GOTMPDIR='D:\gotmp'

BASE_SRC=$OUT/src-base
FINAL_BIN=$OUT/bin/final.exe
BASE_BIN=$OUT/bin/base.exe
FAILED=()

# --- command helpers ---------------------------------------------------------

show() { local a; printf '  '; for a in "$@"; do printf '%q ' "$a"; done; printf '\n'; }

# x CMD...: print, and unless dry, run.
x() { show "$@"; [ $DRY = 1 ] || "$@"; }

# in_dir DIR LOG CMD...: run CMD in DIR with all output in LOG.
in_dir() {
  local dir=$1 log=$2; shift 2
  printf '  (cd %q &&' "$dir"; local a; for a in "$@"; do printf ' %q' "$a"; done
  printf ' > %q 2>&1)\n' "$log"
  [ $DRY = 1 ] && return 0
  (cd "$dir" && "$@") > "$log" 2>&1
}

# --- entries of KEPT ---------------------------------------------------------

# Parsed once with builtins only: starting a subshell is slow in Git Bash.
NAMES=()
declare -A CONF ON OFF
for e in "${KEPT[@]}"; do
  IFS='|' read -r n c on off <<<"$e"
  [[ $n =~ ^[a-z0-9-]+$ ]] || die "KEPT: bad name in '$e'"
  [ -z "${CONF[$n]:-}" ] || die "KEPT: $n is listed twice"
  [ -n "$on$off" ] || die "KEPT $n: ON and OFF are both empty"
  for one in ${c//,/ }; do has "$CONFIGS" "$one" || die "KEPT $n: config $one is not in CONFIGS=$CONFIGS"; done
  [ -n "$c" ] || die "KEPT $n: no configs"
  NAMES+=("$n") CONF[$n]=$c ON[$n]=$on OFF[$n]=$off
done

overlaps() { local c; for c in ${1//,/ }; do has "$2" "$c" && return 0; done; return 1; }

# knobs CONFIGS [LEFT_OUT]: fills FLAGS with the flags of the kept code for a run
# of CONFIGS, with the change named LEFT_OUT undone.
knobs() {
  local configs=$1 out=${2:-} n
  local -a words
  FLAGS=()
  for n in ${NAMES[@]+"${NAMES[@]}"}; do
    overlaps "${CONF[$n]}" "$configs" || continue
    if [ "$n" = "$out" ]; then read -r -a words <<<"${OFF[$n]}"; else read -r -a words <<<"${ON[$n]}"; fi
    FLAGS+=(${words[@]+"${words[@]}"})
  done
  [ -z "$MODELS_DIR" ] || FLAGS+=(-models "$MODELS_DIR")
}

# --- sets --------------------------------------------------------------------

split_of() { # set, test|dev
  if [ "$2" = test ]; then echo test; elif [ "$1" = scifact ]; then echo train; else echo dev; fi
}
input() { # set, split: fills IN
  case $1 in
    restic) IN=(-code "$CODE" -split "$2") ;;
    *) IN=(-data "$BEIR/$1" -split "$2") ;;
  esac
}
QSPLIT=test; [ $DEV = 1 ] && QSPLIT=dev
LIMIT=(); [ "$MAXQ" = 0 ] || LIMIT=(-max-queries "$MAXQ")

# bench CWD BIN WORK JSON ARGS...: one measurement. A finished report is kept.
bench() {
  local cwd=$1 bin=$2 work=$3 json=$4; shift 4
  if [ $DRY = 0 ] && [ -s "$json" ]; then echo "  keeping $json"; return 0; fi
  x mkdir -p "$(dirname "$json")" "$work"
  if ! in_dir "$cwd" "${json%.json}.log" "$bin" "$@" -work "$work" -out "$json.part"; then
    echo "  FAILED: see ${json%.json}.log" >&2
    FAILED+=("$json")
    return 0
  fi
  x mv "$json.part" "$json"
  [ $DRY = 1 ] || grep -E '^(\| |longfact:)' "${json%.json}.log" || true
}

# --- preparation -------------------------------------------------------------

echo "== settings: out $OUT, source $ROOT at $(git -C "$ROOT" rev-parse --short HEAD), base $BASE_REF, split $QSPLIT"
for n in ${NAMES[@]+"${NAMES[@]}"}; do echo "   kept: $n"; done

if [ -n "$(git -C "$ROOT" status --porcelain --untracked-files=no)" ]; then
  if [ $DRY = 1 ] || [ $DEV = 1 ]; then echo "t13: warning: the tree has uncommitted changes" >&2
  else die "the tree has uncommitted changes: commit them, so the report names what was measured"; fi
fi

# Reports of other settings must not be picked up as this run's.
fingerprint() {
  echo "head $(git -C "$ROOT" rev-parse HEAD)"
  echo "base $BASE_REF"
  echo "configs $CONFIGS"
  printf 'kept %s\n' "${KEPT[@]}"
  echo "models $MODELS_DIR book-model $BOOK_MODEL"
  echo "dev $DEV max-queries $MAXQ"
}
if [ $DRY = 0 ]; then
  mkdir -p "$OUT"
  if [ -f "$OUT/settings.txt" ]; then
    diff <(fingerprint) "$OUT/settings.txt" >/dev/null || die "$OUT holds reports of other settings (see settings.txt); use another directory"
  else
    fingerprint > "$OUT/settings.txt"
  fi
fi

echo "== build"
x mkdir -p "$OUT/bin"
if [ $DRY = 1 ] || [ ! -d "$BASE_SRC" ]; then
  x git -C "$ROOT" worktree add --detach "$BASE_SRC" "$BASE_REF"
fi
if [ $DRY = 0 ]; then
  [ "$(git -C "$BASE_SRC" rev-parse HEAD)" = "$(git -C "$ROOT" rev-parse "$BASE_REF^{commit}")" ] ||
    die "$BASE_SRC is not at $BASE_REF"
fi
# The model and the ONNX runtime are not in git.
for f in model.id model.onnx onnxruntime.dll vocab.txt; do
  x cp "$ROOT/internal/ai/localembedder/assets/$f" "$BASE_SRC/internal/ai/localembedder/assets/$f"
done
x go -C "$BASE_SRC/bench" build -o "$BASE_BIN" ./cmd/retrieval
x go -C "$ROOT/bench" build -o "$FINAL_BIN" ./cmd/retrieval

# A flag of an unmerged branch would otherwise fail hours in.
if [ $DRY = 0 ]; then
  help=$("$FINAL_BIN" -h 2>&1 || true)
  for n in ${NAMES[@]+"${NAMES[@]}"}; do
    for w in ${ON[$n]} ${OFF[$n]}; do
      case $w in
        -[a-z]*) grep -qE "^ +$w( |$)" <<<"$help" || die "KEPT $n: this source has no flag $w" ;;
      esac
    done
  done
fi

# --- quality -----------------------------------------------------------------

if has "$PHASES" quality; then
  for set in ${SETS//,/ }; do
    echo "== quality $set $(split_of $set $QSPLIT) ($(date +%T))"
    input $set "$(split_of $set $QSPLIT)"
    bench "$BASE_SRC/bench" "$BASE_BIN" "$OUT/work-base" "$OUT/quality/$set-base.json" \
      "${IN[@]}" -config "$CONFIGS" -reuse ${LIMIT[@]+"${LIMIT[@]}"}
    knobs "$CONFIGS"
    bench "$ROOT/bench" "$FINAL_BIN" "$OUT/work-final" "$OUT/quality/$set-final.json" \
      "${IN[@]}" -config "$CONFIGS" -reuse ${LIMIT[@]+"${LIMIT[@]}"} ${FLAGS[@]+"${FLAGS[@]}"}
    for n in ${NAMES[@]+"${NAMES[@]}"}; do
      c=${CONF[$n]}
      knobs "$c" "$n"
      bench "$ROOT/bench" "$FINAL_BIN" "$OUT/work-final" "$OUT/quality/$set-without-$n.json" \
        "${IN[@]}" -config "$c" -reuse ${LIMIT[@]+"${LIMIT[@]}"} ${FLAGS[@]+"${FLAGS[@]}"}
    done
    if [ $set = restic ] && [ $WHOLE_REF = 1 ]; then
      knobs "$CONFIGS"
      bench "$ROOT/bench" "$FINAL_BIN" "$OUT/work-whole" "$OUT/quality/$set-whole-w512.json" \
        "${IN[@]}" -config "$CONFIGS" -reuse ${LIMIT[@]+"${LIMIT[@]}"} ${FLAGS[@]+"${FLAGS[@]}"} \
        -whole -chunk-tokens 1000000 -window 512
    fi
  done
fi

# --- long facts --------------------------------------------------------------

# Only Retrieve runs here: Search knobs (-group, -fusion, -ident-boost) passed
# with it are recorded in the report but not read by the longfact run.
if has "$PHASES" longfact; then
  for facts in longfact longfact-heldout; do
    dir=$ROOT/bench/testdata/$facts
    if [ ! -d "$dir" ]; then echo "== $facts: not in this source, skipped"; continue; fi
    echo "== $facts ($(date +%T))"
    bench "$BASE_SRC/bench" "$BASE_BIN" "$OUT/work-base" "$OUT/longfact/$facts-base.json" \
      -config longfact -longfact "$dir"
    knobs retrieve
    bench "$ROOT/bench" "$FINAL_BIN" "$OUT/work-final" "$OUT/longfact/$facts-final.json" \
      -config longfact -longfact "$dir" ${FLAGS[@]+"${FLAGS[@]}"}
    for n in ${NAMES[@]+"${NAMES[@]}"}; do
      overlaps "${CONF[$n]}" retrieve || continue
      knobs retrieve "$n"
      bench "$ROOT/bench" "$FINAL_BIN" "$OUT/work-final" "$OUT/longfact/$facts-without-$n.json" \
        -config longfact -longfact "$dir" ${FLAGS[@]+"${FLAGS[@]}"}
    done
  done
fi

# --- books -------------------------------------------------------------------

# book ARM SOURCE MODEL: builds the C library from SOURCE and scores both books
# with a copy of its demo, so the PDF index is built afresh in an empty cache.
book() {
  local arm=$1 src=$2 model=$3 dir=$OUT/books/$1 lib=$OUT/books/$1/libzenith.dll b name pdf
  if [ $DRY = 0 ] && [ -f "$dir/done" ]; then echo "  keeping $dir"; return 0; fi
  # A cache left by an interrupted run is not fresh: take a new directory.
  if [ $DRY = 0 ] && [ -d "$dir/demo" ]; then dir=$dir/retry-$(date +%H%M%S); lib=$dir/libzenith.dll; fi
  x mkdir -p "$dir/demo/eval" "$dir/bindings/python/zenith"
  x cp "$src/demo/pdf_search.py" "$dir/demo/"
  for name in run_eval database_internals linux_basics; do x cp "$src/demo/eval/$name.py" "$dir/demo/eval/"; done
  x cp "$src"/bindings/python/zenith/*.py "$dir/bindings/python/zenith/"
  x go -C "$src" build -buildmode=c-shared -o "$lib" ./cmd/libzenith
  for b in "database_internals:Database Internals.pdf" "linux_basics:Linux-Basics-Course-Study-Guide-1-1.pdf"; do
    name=${b%%:*} pdf=$BOOKS_DIR/${b#*:}
    [ $DRY = 1 ] || [ -f "$pdf" ] || die "no book at $pdf (set BOOKS_DIR)"
    if ! in_dir "$dir" "$OUT/books/$name-$arm.txt" env "ZENITH_LIB=$lib" "ZENITH_MODEL=$model" \
      python demo/eval/run_eval.py "$name" "$pdf"; then
      echo "  FAILED: see $OUT/books/$name-$arm.txt" >&2
      FAILED+=("$OUT/books/$name-$arm.txt")
      return 0
    fi
    [ $DRY = 1 ] || { echo "  $name $arm"; cat "$OUT/books/$name-$arm.txt"; }
  done
  x touch "$OUT/books/$1/done"
}

# A guard, not a chooser. It uses Search with library defaults: knobs passed to
# the bench are not seen here.
if has "$PHASES" books; then
  echo "== books ($(date +%T))"
  book base "$BASE_SRC" ""
  book final "$ROOT" "$BOOK_MODEL"
fi

# --- latency -----------------------------------------------------------------

# Anything listed here is competing for the CPU.
BUSY="Get-Process | Where-Object ProcessName -match '^(retrieval|final|base|arms|ablate|t\d+|compile|link|python)$' | ForEach-Object { \$_.ProcessName + ' ' + \$_.Id }"

quiet_check() {
  echo "  clock and other measuring processes:"
  if [ $DRY = 1 ]; then
    show typeperf -sc 3 '\Processor Information(_Total)\% Processor Performance'
    show powershell -NoProfile -Command "$BUSY"
    return 0
  fi
  typeperf -sc 3 '\Processor Information(_Total)\% Processor Performance' | tee -a "$OUT/latency/clock.txt" || true
  powershell -NoProfile -Command "$BUSY" | tee -a "$OUT/latency/clock.txt" || true
}

# On the dev splits: timing needs no further look at test. Arms run one after
# another; the order flips every repeat so that drift does not favour one.
if has "$PHASES" latency; then
  x mkdir -p "$OUT/latency"
  arms=(base final)
  [ $LAT_LOO = 1 ] && for n in ${NAMES[@]+"${NAMES[@]}"}; do arms+=("without-$n"); done
  for rep in $(seq 1 "$LAT_REPS"); do
    order=("${arms[@]}")
    if [ $((rep % 2)) = 0 ]; then
      order=(); for ((i = ${#arms[@]} - 1; i >= 0; i--)); do order+=("${arms[i]}"); done
    fi
    for set in ${SETS//,/ }; do
      echo "== latency $set repeat $rep ($(date +%T))"
      input $set "$(split_of $set dev)"
      quiet_check
      for arm in "${order[@]}"; do
        json=$OUT/latency/$set-$arm-r$rep.json
        case $arm in
          base)
            bench "$BASE_SRC/bench" "$BASE_BIN" "$OUT/work-base" "$json" \
              "${IN[@]}" -config "$CONFIGS" -reuse ${LIMIT[@]+"${LIMIT[@]}"} ;;
          final)
            knobs "$CONFIGS"
            bench "$ROOT/bench" "$FINAL_BIN" "$OUT/work-final" "$json" \
              "${IN[@]}" -config "$CONFIGS" -reuse ${LIMIT[@]+"${LIMIT[@]}"} ${FLAGS[@]+"${FLAGS[@]}"} ;;
          without-*)
            n=${arm#without-}; c=${CONF[$n]}
            knobs "$c" "$n"
            bench "$ROOT/bench" "$FINAL_BIN" "$OUT/work-final" "$json" \
              "${IN[@]}" -config "$c" -reuse ${LIMIT[@]+"${LIMIT[@]}"} ${FLAGS[@]+"${FLAGS[@]}"} ;;
        esac
      done
    done
  done
  if [ $DRY = 0 ]; then
    # p50 | p95 | p99 of every run, from the result tables.
    for f in "$OUT"/latency/*-r*.log; do
      awk -F'|' -v f="$(basename "$f" .log)" '/^\| / && !/^\| config/ {print f, $2, "p50", $8, "p95", $9, "p99", $10}' "$f"
    done | tee "$OUT/latency/summary.txt"
  fi
fi

# --- unanswerable ------------------------------------------------------------

# unans ARM FLAGS...: one run of the unanswerable command (dev splits, no test).
unans() {
  local arm=$1; shift
  local json=$OUT/unans/$arm.json
  if [ $DRY = 0 ] && [ -s "$json" ]; then echo "  keeping $json"; return 0; fi
  x mkdir -p "$OUT/unans" "$OUT/work-unans"
  if ! in_dir "$ROOT/bench" "$OUT/unans/$arm.log" "$OUT/bin/unanswerable.exe" -beir "$BEIR"     -code "${UNANS_CODE:-$ROOT/internal}" -longfact "$ROOT/bench/testdata/longfact"     -work "$OUT/work-unans" -out "$json.part" "$@"; then
    echo "  FAILED: see $OUT/unans/$arm.log" >&2
    FAILED+=("$json")
    return 0
  fi
  x mv "$json.part" "$json"
  [ $DRY = 1 ] || grep '^|' "$OUT/unans/$arm.log" || true
}

# Retrieve only: Search knobs are not read by this command. The baseline has no
# such command, so the arms are the kept code with and without each change.
if has "$PHASES" unans; then
  if [ $UNANS != 1 ]; then
    echo "== unanswerable: skipped, UNANS is not 1"
  elif [ ! -d "$ROOT/bench/cmd/unanswerable" ]; then
    echo "== unanswerable: skipped, this source has no bench/cmd/unanswerable"
  else
    echo "== unanswerable ($(date +%T))"
    x go -C "$ROOT/bench" build -o "$OUT/bin/unanswerable.exe" ./cmd/unanswerable
    knobs retrieve
    unans final ${FLAGS[@]+"${FLAGS[@]}"}
    for n in ${NAMES[@]+"${NAMES[@]}"}; do
      overlaps "${CONF[$n]}" retrieve || continue
      knobs retrieve "$n"
      unans "without-$n" ${FLAGS[@]+"${FLAGS[@]}"}
    done
  fi
fi

# --- comparisons -------------------------------------------------------------

# cmp BEFORE AFTER NAME: the change from BEFORE to AFTER with its interval.
cmp_reports() {
  if [ $DRY = 0 ] && { [ ! -s "$1" ] || [ ! -s "$2" ]; }; then return 0; fi
  if ! in_dir "$ROOT/bench" "$OUT/compare/$3.txt" "$FINAL_BIN" -compare "$1" "$2"; then
    echo "  FAILED: see $OUT/compare/$3.txt" >&2
    FAILED+=("$OUT/compare/$3.txt")
  fi
}

if has "$PHASES" compare; then
  echo "== compare: positive = better in the kept configuration"
  x mkdir -p "$OUT/compare"
  for set in ${SETS//,/ }; do
    q=$OUT/quality/$set
    cmp_reports "$q-base.json" "$q-final.json" "$set-base-to-final"
    for n in ${NAMES[@]+"${NAMES[@]}"}; do cmp_reports "$q-without-$n.json" "$q-final.json" "$set-gain-of-$n"; done
    if [ $set = restic ] && [ $WHOLE_REF = 1 ]; then
      cmp_reports "$q-whole-w512.json" "$q-final.json" "$set-whole-w512-to-final"
    fi
  done
  for facts in longfact longfact-heldout; do
    l=$OUT/longfact/$facts
    cmp_reports "$l-base.json" "$l-final.json" "$facts-base-to-final"
    for n in ${NAMES[@]+"${NAMES[@]}"}; do cmp_reports "$l-without-$n.json" "$l-final.json" "$facts-gain-of-$n"; done
  done
  if [ $DRY = 0 ]; then
    cat "$OUT"/compare/*.txt 2>/dev/null || true
    echo "== significant losses on nDCG@10 or Recall@10 (interval entirely below zero)"
    # "set config metric mean [lo, hi]": hi starts with "-" only when below zero.
    grep -HE ' (ndcg|recall)@10 .*, -[0-9.]+\]' "$OUT"/compare/*.txt | grep -v whole-w512 ||
      echo "  none in the reports that exist"
    echo "== long facts (accept: at least 7 of 9)"
    grep -H '^longfact:' "$OUT"/longfact/*.log 2>/dev/null || true
    echo "Check by hand: the gain each rule asked for, mean tokens up at most 15%, and the book guards."
  fi
fi

if [ ${#FAILED[@]} -gt 0 ]; then
  echo "t13: ${#FAILED[@]} step(s) failed:" >&2
  printf '  %s\n' "${FAILED[@]}" >&2
  exit 1
fi
echo "t13: done ($(date +%T)). Remove the baseline checkout with: git -C $ROOT worktree remove --force $BASE_SRC"
