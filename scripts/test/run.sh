#!/usr/bin/env bash
# Layered test runner for agents_im.
#
# One entrypoint for every test layer. Each layer runs as an isolated script and
# its full output is captured under <out>/logs/. A failing layer does not hide
# the other layers: CI mode keeps going and the summary reports every layer.
#
# Exit codes:
#   0  all selected layers passed or skipped
#   1  at least one selected layer failed (or was not runnable)
#   2  usage error / unknown layer
#
# Layer scripts share one contract (see scripts/test/lib.sh):
#   0 = pass, 1 = fail, 77 = skipped (never reported as pass).
#
# Usage:
#   bash scripts/test/run.sh                       # l0,l1,l2,l3
#   bash scripts/test/run.sh --layer l0,l1
#   bash scripts/test/run.sh --layer l0 --ci --json
#   bash scripts/test/run.sh --layer l3 --out reports/manual-l3
#   bash scripts/test/run.sh --list
set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib.sh
source "${SCRIPT_DIR}/lib.sh"
ROOT="$(test_repo_root)"
cd "${ROOT}"

CI=0
JSON=0
OUT=""
LIST=0
LAYERS_ARG=""
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"

usage() {
  cat <<'EOF'
agents_im layered test runner

Usage:
  bash scripts/test/run.sh [options]

Options:
  --layer, --layers LIST  Comma-separated layers (default: l0,l1,l2,l3).
                          IDs: l0 l1 l2 l3 l4 l4.5 l5 l6
                          Aliases: unit contract integration protocol webmcp
                                   browser agent nonfunc all
  --ci                    CI mode: plain output, keep running after a failure.
  --json                  Print summary.json to stdout (progress goes to stderr).
  --out DIR               Report directory (default: reports/<UTC timestamp>).
  --list                  List layers and their scripts, then exit.
  -h, --help              Show this help.

Environment (consumed by individual layers):
  L0  none
  L1  UPDATE_GOLDEN=1 to refresh contract goldens (review the diff!)
  L2  DATABASE_URL or AGENTS_IM_POSTGRES_DSN, optional REDIS_ADDR,
      KAFKA_BROKERS, TEST_DB_MIGRATE=1
  L3  BASE_URL, WEB_TOKEN, MCP_BASE_URL, MCP_TOKEN, WS_URL, ISSUER_URL

Reports:
  <out>/summary.md   human-readable summary
  <out>/summary.json machine-readable summary
  <out>/logs/<id>.log  full layer output

Exit codes: 0 pass/skip, 1 failure, 2 usage error.
EOF
}

die_usage() {
  printf 'error: %s\n\n' "$1" >&2
  usage >&2
  exit 2
}

normalize_layer() {
  local raw
  raw="$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]' | tr -d '[:space:]')"
  case "${raw}" in
    l0 | unit) printf 'l0' ;;
    l1 | contract) printf 'l1' ;;
    l2 | integration) printf 'l2' ;;
    l3 | protocol) printf 'l3' ;;
    l4 | webmcp) printf 'l4' ;;
    l4.5 | l45 | browser) printf 'l4.5' ;;
    l5 | agent) printf 'l5' ;;
    l6 | nonfunc | non-functional) printf 'l6' ;;
    all) printf 'all' ;;
    *) return 1 ;;
  esac
}

all_layers() {
  printf '%s\n' "l0 l1 l2 l3 l4 l4.5 l5 l6"
}

default_layers() {
  printf '%s\n' "l0 l1 l2 l3"
}

layer_name() {
  case "$1" in
    l0) printf 'L0 unit' ;;
    l1) printf 'L1 contract' ;;
    l2) printf 'L2 integration' ;;
    l3) printf 'L3 protocol' ;;
    l4) printf 'L4 webmcp (reserved)' ;;
    l4.5) printf 'L4.5 browser (reserved)' ;;
    l5) printf 'L5 agent (reserved)' ;;
    l6) printf 'L6 non-functional (reserved)' ;;
    *) return 1 ;;
  esac
}

layer_script() {
  case "$1" in
    l0) printf '%s\n' "${SCRIPT_DIR}/layers/l0_unit.sh" ;;
    l1) printf '%s\n' "${SCRIPT_DIR}/layers/l1_contract.sh" ;;
    l2) printf '%s\n' "${SCRIPT_DIR}/layers/l2_integration.sh" ;;
    l3) printf '%s\n' "${SCRIPT_DIR}/layers/l3_protocol.sh" ;;
    l4) printf '%s\n' "${SCRIPT_DIR}/layers/l4_webmcp.sh" ;;
    l4.5) printf '%s\n' "${SCRIPT_DIR}/layers/l45_browser.sh" ;;
    l5) printf '%s\n' "${SCRIPT_DIR}/layers/l5_agent.sh" ;;
    l6) printf '%s\n' "${SCRIPT_DIR}/layers/l6_nonfunc.sh" ;;
    *) return 1 ;;
  esac
}

say() {
  if [[ ${JSON} -eq 1 ]]; then
    printf '%s\n' "$*" >&2
  else
    printf '%s\n' "$*"
  fi
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --layer | --layers)
      [[ $# -ge 2 ]] || die_usage "$1 requires a value"
      LAYERS_ARG="${LAYERS_ARG:+${LAYERS_ARG},}$2"
      shift 2
      ;;
    --layer=* | --layers=*)
      LAYERS_ARG="${LAYERS_ARG:+${LAYERS_ARG},}${1#*=}"
      shift
      ;;
    --ci)
      CI=1
      shift
      ;;
    --json)
      JSON=1
      shift
      ;;
    --out)
      [[ $# -ge 2 ]] || die_usage "--out requires a directory"
      OUT="$2"
      shift 2
      ;;
    --out=*)
      OUT="${1#*=}"
      shift
      ;;
    --list)
      LIST=1
      shift
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      die_usage "unknown argument: $1"
      ;;
  esac
done

if [[ ${LIST} -eq 1 ]]; then
  printf '%-6s %-28s %s\n' "ID" "NAME" "SCRIPT"
  for layer in $(all_layers); do
    printf '%-6s %-28s %s\n' "${layer}" "$(layer_name "${layer}")" "${SCRIPT_DIR}/layers/$(basename "$(layer_script "${layer}")")"
  done
  exit 0
fi

# Resolve the requested layer list.
RAW_LAYERS="${LAYERS_ARG:-$(default_layers)}"
SELECTED=""
for raw in $(printf '%s' "${RAW_LAYERS}" | tr ',' ' '); do
  [[ -n "${raw}" ]] || continue
  if ! layer="$(normalize_layer "${raw}")"; then
    die_usage "unknown layer: ${raw} (see --list)"
  fi
  if [[ "${layer}" == "all" ]]; then
    for candidate in $(all_layers); do
      case " ${SELECTED} " in
        *" ${candidate} "*) ;;
        *) SELECTED="${SELECTED:+${SELECTED} }${candidate}" ;;
      esac
    done
    continue
  fi
  case " ${SELECTED} " in
    *" ${layer} "*) ;;
    *) SELECTED="${SELECTED:+${SELECTED} }${layer}" ;;
  esac
done

[[ -n "${SELECTED}" ]] || die_usage "no layers selected"

if [[ -z "${OUT}" ]]; then
  OUT="${ROOT}/reports/${STAMP}"
fi
LOG_DIR="${OUT}/logs"
mkdir -p "${LOG_DIR}" || {
  printf 'error: cannot create report directory %s\n' "${OUT}" >&2
  exit 2
}

GIT_COMMIT="$(git -C "${ROOT}" rev-parse --short HEAD 2>/dev/null || printf 'unknown')"
GIT_BRANCH="$(git -C "${ROOT}" rev-parse --abbrev-ref HEAD 2>/dev/null || printf 'unknown')"
GIT_DIRTY="false"
if [[ -n "$(git -C "${ROOT}" status --porcelain 2>/dev/null)" ]]; then
  GIT_DIRTY="true"
fi

RESULTS="${OUT}/.layers.tsv"
: >"${RESULTS}"

say "==> agents_im layered tests"
say "    mode:   $([[ ${CI} -eq 1 ]] && printf ci || printf local)"
say "    layers: ${SELECTED}"
say "    report: ${OUT}"
if [[ ${CI} -eq 0 ]]; then
  say "    note:   local mode stops at the first failing layer; use --ci to run all"
fi
say ""

FAILED=0

for layer in ${SELECTED}; do
  name="$(layer_name "${layer}")"
  script="$(layer_script "${layer}")"
  log_rel="logs/${layer}.log"
  log="${OUT}/${log_rel}"
  start="${SECONDS}"

  if [[ ! -f "${script}" ]]; then
    printf 'CHECK FAIL layer-script (missing)\nSKIP: none\n' >"${log}"
    printf 'error: layer script not found: %s\n' "${script}" >>"${log}"
    rc=1
  else
    say "[${layer}] ${name} ... running"
    (
      cd "${ROOT}" || exit 1
      exec bash "${script}"
    ) >"${log}" 2>&1
    rc=$?
  fi
  duration=$((SECONDS - start))

  case "${rc}" in
    0)
      status="passed"
      ;;
    77)
      status="skipped"
      ;;
    *)
      status="failed"
      FAILED=$((FAILED + 1))
      ;;
  esac

  reason=""
  if [[ "${status}" == "failed" ]]; then
    reason="$(grep -m1 -E '^CHECK FAIL ' "${log}" 2>/dev/null | sed -E 's/^CHECK FAIL //' | tr '|' '/')"
    [[ -n "${reason}" ]] || reason="exit ${rc}"
  elif [[ "${status}" == "skipped" ]]; then
    reason="$(grep -m1 -E '^SKIP: ' "${log}" 2>/dev/null | sed -E 's/^SKIP: //' | tr '|' '/')"
    [[ -n "${reason}" ]] || reason="layer reported skip without a reason"
  fi
  printf '%s|%s|%s|%s|%s|%s|%s\n' \
    "${layer}" "${name}" "${status}" "${rc}" "${duration}" "${log_rel}" "${reason}" >>"${RESULTS}"

  case "${status}" in
    passed) say "[${layer}] ${name} ... PASS (${duration}s)" ;;
    skipped) say "[${layer}] ${name} ... SKIP (${duration}s) — ${reason}" ;;
    failed) say "[${layer}] ${name} ... FAIL (${duration}s) — ${reason}" ;;
  esac

  if [[ "${status}" == "failed" ]]; then
    say "    --- last 40 lines of ${log_rel} ---"
    tail -n 40 "${log}" 2>/dev/null | sed 's/^/    /' | while IFS= read -r line; do
      say "${line}"
    done
    say "    --- end of ${log_rel} ---"
    if [[ ${CI} -eq 0 ]]; then
      say ""
      say "stopping after the first failed layer (rerun with --ci to run every layer)"
      break
    fi
  fi
done

# Build summary.md / summary.json from .layers.tsv + captured logs.
if ! command -v python3 >/dev/null 2>&1; then
  printf 'error: python3 is required to render the test report\n' >&2
  exit 1
fi

python3 - "${OUT}" "${RESULTS}" "${CI}" "${GIT_COMMIT}" "${GIT_BRANCH}" "${GIT_DIRTY}" "${STAMP}" <<'PY'
import json
import os
import sys
from datetime import datetime, timezone

out_dir, results_path, ci, commit, branch, dirty, stamp = sys.argv[1:8]

layers = []
with open(results_path, encoding="utf-8") as handle:
    for line in handle:
        line = line.rstrip("\n")
        if not line:
            continue
        parts = line.split("|")
        while len(parts) < 7:
            parts.append("")
        layer_id, name, status, exit_code, duration, log_rel, reason = parts[:7]
        log_path = os.path.join(out_dir, log_rel)
        checks = {"pass": 0, "fail": 0, "skip": 0}
        failures = []
        skips = []
        if os.path.isfile(log_path):
            with open(log_path, encoding="utf-8", errors="replace") as log:
                for raw in log:
                    raw = raw.rstrip("\n")
                    if raw.startswith("CHECK PASS "):
                        checks["pass"] += 1
                    elif raw.startswith("CHECK FAIL "):
                        checks["fail"] += 1
                        failures.append(raw[len("CHECK FAIL "):])
                    elif raw.startswith("CHECK SKIP "):
                        checks["skip"] += 1
                    elif raw.startswith("SKIP: "):
                        skips.append(raw[len("SKIP: "):])
        layers.append({
            "id": layer_id,
            "name": name,
            "status": status,
            "exit_code": int(exit_code) if exit_code.lstrip("-").isdigit() else None,
            "duration_seconds": int(duration) if duration.isdigit() else 0,
            "required": layer_id in ("l0", "l1", "l2", "l3"),
            "reason": reason,
            "checks": checks,
            "failures": failures,
            "skips": skips,
            "log": log_rel,
        })

failed = sum(1 for layer in layers if layer["status"] == "failed")
skipped = sum(1 for layer in layers if layer["status"] == "skipped")
passed = sum(1 for layer in layers if layer["status"] == "passed")
ok = failed == 0 and passed + skipped > 0

summary = {
    "schema_version": 1,
    "generated_at": datetime.now(timezone.utc).isoformat(timespec="seconds"),
    "run_id": stamp,
    "mode": "ci" if ci == "1" else "local",
    "git": {"commit": commit, "branch": branch, "dirty": dirty == "true"},
    "layers": layers,
    "totals": {"passed": passed, "failed": failed, "skipped": skipped},
    "ok": ok,
}

summary_json = os.path.join(out_dir, "summary.json")
with open(summary_json, "w", encoding="utf-8") as handle:
    json.dump(summary, handle, ensure_ascii=False, indent=2)
    handle.write("\n")

def cell(value):
    return str(value).replace("|", "\\|")

lines = [
    "# agents_im layered test summary",
    "",
    f"- run: `{stamp}`",
    f"- mode: `{summary['mode']}`",
    f"- commit: `{commit}` ({branch}{', dirty working tree' if summary['git']['dirty'] else ''})",
    f"- totals: **{passed} passed**, **{failed} failed**, **{skipped} skipped**",
    "",
    "| Layer | Name | Status | Checks (P/F/S) | Duration | Log |",
    "| --- | --- | --- | --- | --- | --- |",
]
for layer in layers:
    checks = layer["checks"]
    check_cell = f"{checks['pass']}/{checks['fail']}/{checks['skip']}"
    lines.append(
        f"| `{layer['id']}` | {cell(layer['name'])} | {layer['status'].upper()} | {check_cell} | {layer['duration_seconds']}s | [{layer['log']}]({layer['log']}) |"
    )

failures = [(layer["id"], item) for layer in layers for item in layer["failures"]]
skips = [(layer["id"], item) for layer in layers for item in layer["skips"]]
if failures:
    lines += ["", "## Failures", ""]
    for layer_id, item in failures:
        lines.append(f"- `{layer_id}` {item}")
if skips:
    lines += ["", "## Skipped checks", ""]
    for layer_id, item in skips:
        lines.append(f"- `{layer_id}` {item}")
if not failures and not skips:
    lines += ["", "No failures or skipped checks."]
lines += ["", f"Result: **{'PASS' if ok else 'FAIL'}**", ""]

summary_md = os.path.join(out_dir, "summary.md")
with open(summary_md, "w", encoding="utf-8") as handle:
    handle.write("\n".join(lines))
PY
REPORT_STATUS=$?

say ""
if [[ ${REPORT_STATUS} -ne 0 ]]; then
  printf 'error: failed to render the test report\n' >&2
  exit 1
fi
say "summary: ${OUT}/summary.md"
if [[ ${JSON} -eq 1 ]]; then
  cat "${OUT}/summary.json"
fi
if [[ ${FAILED} -gt 0 ]]; then
  exit 1
fi
exit 0
