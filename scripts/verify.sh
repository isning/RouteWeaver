#!/usr/bin/env bash
# Local and CI invoke the same named gates. Requested absent stages fail.
set -euo pipefail
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"
MODE=${1:-quick}
case "$MODE" in quick|full|static|secrets|backend|backend_core|backend_backup|backend_httpapi|backend_store|backend_managed|web|api|browser|browser_native|native|runtime|managed|package) ;;
  *) echo 'Usage: scripts/verify.sh [quick|full|static|secrets|backend|backend_core|backend_backup|backend_httpapi|backend_store|backend_managed|web|api|browser|browser_native|native|runtime|managed|package]' >&2; exit 2 ;;
esac
export npm_config_cache=${npm_config_cache:-"$ROOT/bin/cache/npm"}
GO_TEST_PARALLEL_ARGS=()
if [[ -n "${ROUTEWEAVER_GO_TEST_PARALLELISM:-}" ]]; then
  if [[ ! "$ROUTEWEAVER_GO_TEST_PARALLELISM" =~ ^[1-9][0-9]*$ ]]; then
    echo 'ROUTEWEAVER_GO_TEST_PARALLELISM must be a positive integer.' >&2
    exit 2
  fi
  GO_TEST_PARALLEL_ARGS=(-p="$ROUTEWEAVER_GO_TEST_PARALLELISM")
fi
stage() { printf '\n== %s ==\n' "$1"; shift; "$@"; }
static_gate() {
  stage 'Tracked operator-state exclusion' python3 scripts/check-private-files.py
  stage 'Ticket DAG and complete story traceability' python3 scripts/tickets.py check
  # Actual-scanner regressions run in the mandatory, independent secrets gate.
  local helpers=() file
  for file in scripts/test_*.py; do
    if [[ "$file" != scripts/test_secrets.py ]]; then helpers+=("$file"); fi
  done
  stage 'Offline ticket, distribution and CI helper regressions' env PYTHONPATH="$ROOT/scripts${PYTHONPATH:+:$PYTHONPATH}" python3 -m unittest "${helpers[@]}"
  stage 'Architecture guard negative fixtures' scripts/go.sh test ./scripts/check-architecture
  stage 'Production dependency direction' scripts/go.sh run ./scripts/check-architecture
  stage 'GitHub Actions workflow syntax and contracts (pinned actionlint)' scripts/go.sh run github.com/rhysd/actionlint/cmd/actionlint@v1.7.7
}
secrets_gate() {
  stage 'Pinned scanner prerequisite' python3 scripts/security/bootstrap.py
  stage 'Actual secret-scanner rejecting fixtures' python3 -m unittest discover -s scripts -p test_secrets.py
  stage 'Current tree, index and reachable Git history content scan' python3 scripts/check-secrets.py --scope all
}
backend_tests() {
  local inventory packages=()
  # Command substitution propagates inventory errors (process substitution would
  # hide them). Only complete package paths are selected, never individual tests.
  inventory=$(python3 scripts/backend_packages.py "$1")
  mapfile -t packages <<< "$inventory"
  local timeout=20m
  stage "Go behavior and race tests ($1 packages)" scripts/go.sh test -race "${GO_TEST_PARALLEL_ARGS[@]}" -count=1 -timeout="$timeout" "${packages[@]}"
}
go_test_shards() {
  local package="$1" log_prefix="$2" timeout="$3" shard_count="$4"
  if [[ ! "$shard_count" =~ ^[1-9][0-9]*$ ]] || (( shard_count > 24 )); then
    echo 'Go test shard count must be between 1 and 24.' >&2
    return 2
  fi
  local listing pattern pattern_output status=0 index=0
  local patterns=() pids=() logs=()
  stop_go_test_shards() {
    local pid
    for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
    for pid in "${pids[@]}"; do wait "$pid" 2>/dev/null || true; done
  }
  listing=$(scripts/go.sh test -list '^Test' "$package") || return
  pattern_output=$(printf '%s\n' "$listing" | sed -n '/^Test[A-Za-z0-9_]*$/p' | python3 scripts/go_test_shards.py "$shard_count") || return
  mapfile -t patterns <<< "$pattern_output"
  if ((${#patterns[@]} == 0)); then
    echo "No Go tests were discovered for $package." >&2
    return 1
  fi
  mkdir -p "$ROOT/bin/verification"
  trap stop_go_test_shards INT TERM
  for pattern in "${patterns[@]}"; do
    index=$((index + 1))
    local log="$ROOT/bin/verification/${log_prefix}-shard-${index}-of-${#patterns[@]}.log"
    logs+=("$log")
    (
      scripts/go.sh test -race "${GO_TEST_PARALLEL_ARGS[@]}" -count=1 -timeout="$timeout" -run "$pattern" "$package"
    ) >"$log" 2>&1 &
    pids+=("$!")
  done
  for pid in "${pids[@]}"; do
    if ! wait "$pid"; then status=1; fi
  done
  for log in "${logs[@]}"; do cat "$log"; done
  trap - INT TERM
  return "$status"
}
backend_core_gate() {
  stage 'Go formatting' scripts/format.sh --check
  stage 'Go vet' scripts/go.sh vet ./...
  backend_tests core
  stage 'Go build' scripts/go.sh build ./...
}
backend_backup_gate() {
  local shard_count=${ROUTEWEAVER_BACKUP_TEST_SHARDS:-6}
  stage 'Go race tests (complete backup suite, parallel shards)' go_test_shards routeweaver/internal/backup backup 20m "$shard_count"
}
backend_httpapi_gate() {
  local shard_count=${ROUTEWEAVER_HTTPAPI_TEST_SHARDS:-6}
  stage 'Go race tests (complete HTTP API suite, parallel shards)' go_test_shards routeweaver/internal/httpapi httpapi 30m "$shard_count"
}
backend_store_gate() {
  local shard_count=${ROUTEWEAVER_STORE_TEST_SHARDS:-6}
  stage 'Go race tests (complete store suite, parallel shards)' go_test_shards routeweaver/internal/store store 20m "$shard_count"
}
backend_managed_gate() {
  local sb_tags='with_gvisor,with_quic,with_dhcp,with_wireguard,with_utls,with_acme,with_clash_api,with_tailscale,with_ccm,with_ocm,with_cloudflared,with_naive_outbound,with_usbip,with_openvpn,with_openconnect,badlinkname,tfogo_checklinkname0,with_purego'
  stage 'Managed runtime vet (xray)' scripts/go.sh -C runtimes/xray vet ./...
  stage 'Managed runtime behavior and race tests (xray)' scripts/go.sh -C runtimes/xray test -race "${GO_TEST_PARALLEL_ARGS[@]}" -count=1 -timeout=10m ./...
  stage 'Managed runtime build (xray)' scripts/go.sh -C runtimes/xray build ./...
  stage 'Managed runtime vet (sing-box)' scripts/go.sh -C runtimes/sing-box vet -tags "$sb_tags" ./...
  stage 'Managed runtime behavior and race tests (sing-box)' scripts/go.sh -C runtimes/sing-box test -race "${GO_TEST_PARALLEL_ARGS[@]}" -count=1 -timeout=10m -tags "$sb_tags" ./...
  stage 'Managed runtime build (sing-box)' env CGO_ENABLED=0 scripts/go.sh -C runtimes/sing-box build -tags "$sb_tags" ./...
}
backend_gate() {
  backend_core_gate; backend_backup_gate
  backend_httpapi_gate & local httpapi_pid=$!
  backend_store_gate & local store_pid=$!
  local status=0
  if ! wait "$httpapi_pid"; then status=1; fi
  if ! wait "$store_pid"; then status=1; fi
  if ((status)); then return "$status"; fi
  backend_managed_gate
}
web_gate() {
  local args=()
  if [[ -n "${ROUTEWEAVER_WEB_SHARD:-}" ]]; then
    if [[ ! "$ROUTEWEAVER_WEB_SHARD" =~ ^([1-9][0-9]{0,2})/([1-9][0-9]{0,2})$ ]] || (( BASH_REMATCH[1] > BASH_REMATCH[2] )); then
      echo 'Web shard must be a one-based index/total (index <= total, each <= 999).' >&2
      return 2
    fi
    args=("--shard=$ROUTEWEAVER_WEB_SHARD")
  fi
  stage 'Web typecheck' npm --prefix web run typecheck
  stage 'Web behavior tests' npm --prefix web run test -- --maxWorkers="${ROUTEWEAVER_WEB_TEST_WORKERS:-6}" "${args[@]}"
  stage 'Web production build' npm --prefix web run build
}
api_gate() { stage 'Real HTTP API integration (no browser/Vite)' npm --prefix web run test:api; }
browser_gate() {
  local args=() selectors=() inventory label='Browser user tasks (Chromium)'
  if [[ -n "${ROUTEWEAVER_BROWSER_SHARD:-}" ]]; then
    if [[ ! "$ROUTEWEAVER_BROWSER_SHARD" =~ ^([1-9][0-9]{0,2})/([1-9][0-9]{0,2})$ ]] || (( BASH_REMATCH[1] > BASH_REMATCH[2] )); then
      echo 'Browser shard must be a one-based index/total (index <= total, each <= 999).' >&2
      return 2
    fi
    # Use Playwright's complete Chromium inventory, not native count-based
    # sharding (which packs slow shared-fixture journeys into the first job).
    # Command substitution preserves discovery/metadata/selector-check failures.
    inventory=$(python3 scripts/browser_distribution.py "$ROUTEWEAVER_BROWSER_SHARD")
    mapfile -t selectors <<< "$inventory"
    args=(-- "${selectors[@]}")
    label="Browser user tasks (Chromium, shard $ROUTEWEAVER_BROWSER_SHARD only)"
  fi
  stage "$label" npm --prefix web run test:browser "${args[@]}"
}
browser_native_gate() {
  stage 'Same-instance browser/native acceptance' scripts/browser-native.sh
  stage 'Production assets for OIDC login UI' npm --prefix web run build
  stage 'Cross-site OIDC browser cookies and MFA' scripts/go.sh test -tags oidc_browser_acceptance ./internal/httpapi -run '^TestOIDCBrowserCrossSite$' -count=1 -timeout=3m
}
native_gate() { stage 'Pinned native parser integration' scripts/native-cores.sh parsers; }
runtime_gate() { stage 'Explicitly selected native process lifecycle' scripts/native-cores.sh runtime; }
managed_gate() { stage 'Managed native runtime end-to-end' scripts/managed-runtime.sh; }
package_gate() {
  # Smoke executes Linux amd64 bytes; cross-compiles belong to an explicit separate job.
  if [[ "$(scripts/go.sh env GOHOSTOS)/$(scripts/go.sh env GOHOSTARCH)" != linux/amd64 || "$(scripts/go.sh env GOOS)/$(scripts/go.sh env GOARCH)" != linux/amd64 ]]; then
    echo 'The package verification gate requires a Linux amd64 execution host; no cross-compiled smoke pass is claimed.' >&2
    return 2
  fi
  stage 'Exact-source application package (first build)' scripts/package.sh
  local archive=bin/packages/routeweaver-linux-amd64.tar.gz first
  first=$(python3 -c 'import hashlib,sys; print(hashlib.file_digest(open(sys.argv[1],"rb"),"sha256").hexdigest())' "$archive")
  stage 'Independent rebuild for reproducibility' scripts/package.sh
  python3 - "$archive" "$first" <<'PY'
import hashlib,sys
with open(sys.argv[1], 'rb') as stream:
    if hashlib.file_digest(stream, 'sha256').hexdigest() != sys.argv[2]:
        raise SystemExit('Package rebuild differs; deterministic package gate failed')
print('PASS: two consecutive builds from unchanged source produced identical archive bytes.')
PY
  stage 'Extracted package durable-state smoke' python3 scripts/smoke-package.py "$archive"
}
if [[ "$MODE" == full || "$MODE" == quick ]] && [[ -n "${ROUTEWEAVER_WEB_SHARD:-}" ]]; then
  echo 'Full/quick verification cannot select a partial web shard. Unset ROUTEWEAVER_WEB_SHARD.' >&2
  exit 2
fi
case "$MODE" in
  quick) static_gate; backend_gate; web_gate ;;
  full)
    if [[ -n "${ROUTEWEAVER_BROWSER_SHARD:-}" ]]; then
      echo 'Full verification cannot select a partial browser shard. Unset ROUTEWEAVER_BROWSER_SHARD.' >&2
      exit 2
    fi
    if [[ "${ROUTEWEAVER_CLIENT_PROCESS_TESTS:-}" != mihomo,sing-box && "${ROUTEWEAVER_CLIENT_PROCESS_TESTS:-}" != mihomo,sing-box,auto-mihomo,auto-sing-box ]]; then
      echo 'Full verification requires both Mihomo and sing-box client targets on an authorized compatible host.' >&2
      exit 2
    fi
    if [[ "${ROUTEWEAVER_NATIVE_PROCESS_TESTS:-}" != xray,sing-box ]]; then
      echo 'Full verification requires ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray,sing-box on an authorized compatible host. Missing or denied targets are not passes.' >&2
      exit 2
    fi
    static_gate; secrets_gate; backend_gate; web_gate; api_gate; browser_gate; browser_native_gate
    native_gate
    ROUTEWEAVER_CLIENT_PROCESS_TESTS=mihomo,sing-box,auto-mihomo,auto-sing-box runtime_gate
    managed_gate; package_gate ;;
  *) "${MODE}_gate" ;;
esac
if [[ "$MODE" == web && -n "${ROUTEWEAVER_WEB_SHARD:-}" ]]; then
  printf '\nPASS: web shard %s only. All shards must pass before the web gate is complete.\n' "$ROUTEWEAVER_WEB_SHARD"
elif [[ "$MODE" == browser && -n "${ROUTEWEAVER_BROWSER_SHARD:-}" ]]; then
  printf '\nPASS: browser shard %s only. All shards must pass before the browser gate is complete.\n' "$ROUTEWEAVER_BROWSER_SHARD"
else
  printf '\nPASS: %s verification. This is the named gate only, not deployed acceptance or completion of all 35 stories.\n' "$MODE"
fi
