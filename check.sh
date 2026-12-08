#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT_DIR"

run_model_validations() {
  local script
  for script in     scripts/validate-required-files.sh     scripts/validate-paths.sh     scripts/validate-docs.sh     scripts/validate-rules.sh     scripts/validate-no-secrets.sh     scripts/validate-file-size.sh     scripts/validate-no-runtime-pkg-names.sh     scripts/validate-fixtures.sh     scripts/validate-layering.sh     scripts/validate-stack.sh; do
    [[ -x "$script" ]] || { echo "[check:modelo] ERROR: script obrigatório ausente ou sem execução: $script" >&2; exit 1; }
    "$script"
  done
}

run_model_validations

log_macos_checks() {
  bash -n scripts/macos/install.sh scripts/macos/aiceberg-agent-update-launcher.sh scripts/macos/aiceberg-agent-apply-update.sh
  PYTHONDONTWRITEBYTECODE=1 python3 scripts/test_macos_updater.py
  if [[ "$(uname -s)" == Darwin ]]; then
    plutil -lint scripts/macos/com.aiceberg.agent.plist
  fi
}
log_macos_checks
bash -n scripts/linux/aiceberg-agent-apply-update.sh
PYTHONDONTWRITEBYTECODE=1 python3 scripts/test_linux_updater.py
PYTHONDONTWRITEBYTECODE=1 python3 scripts/test_linux_docker_inventory_dpkg.py
PYTHONDONTWRITEBYTECODE=1 python3 scripts/test_browser_linux_network.py

if [[ -f .env ]]; then
  set -a
  # shellcheck disable=SC1091
  source .env
  set +a
fi
if [[ -f configs/agent.env ]]; then
  set -a
  # shellcheck disable=SC1091
  source configs/agent.env
  set +a
fi

log() {
  echo "[check] $*"
}

CGO_CFLAGS="${CGO_CFLAGS:-}"
if [[ "$CGO_CFLAGS" != *-Wno-gnu-folding-constant* ]]; then
  CGO_CFLAGS="${CGO_CFLAGS} -Wno-gnu-folding-constant"
fi
export CGO_CFLAGS

CGO_ENABLED="${CGO_ENABLED:-0}"
export CGO_ENABLED

GOFLAGS="${GOFLAGS:-}"
if [[ "$GOFLAGS" != *-buildvcs=false* ]]; then
  GOFLAGS="${GOFLAGS} -buildvcs=false"
fi
export GOFLAGS

GOLANGCI_LINT_VERSION="${GOLANGCI_LINT_VERSION:-v2.10.1}"
LINT_GO_VERSION="$(go env GOVERSION)"
TOOLS_DIR="$ROOT_DIR/.tools"
TOOLS_BIN="$TOOLS_DIR/bin/${GOLANGCI_LINT_VERSION}-${LINT_GO_VERSION}"
GOLANGCI_LINT_BIN="$TOOLS_BIN/golangci-lint"

ensure_golangci_lint() {
  if [[ -x "$GOLANGCI_LINT_BIN" ]]; then
    return
  fi
  if ! command -v go >/dev/null 2>&1; then
    echo "[check] go not found; cannot install golangci-lint" >&2
    exit 1
  fi
  mkdir -p "$TOOLS_BIN"
  log "install golangci-lint $GOLANGCI_LINT_VERSION"
  GOTOOLCHAIN="$LINT_GO_VERSION" GOBIN="$TOOLS_BIN" go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@${GOLANGCI_LINT_VERSION}"
}

run_golangci_lint() {
  local lint_output
  lint_output="$(mktemp)"

  if "$GOLANGCI_LINT_BIN" run 2>&1 | tee "$lint_output"; then
    rm -f "$lint_output"
    return 0
  fi

  if grep -Eq 'failed to load package cgo|no export data for "runtime/cgo"' "$lint_output"; then
    log "golangci-lint retry after go clean -cache (runtime/cgo export data)"
    go clean -cache
    "$GOLANGCI_LINT_BIN" run
    rm -f "$lint_output"
    return 0
  fi

  rm -f "$lint_output"
  return 1
}

ensure_golangci_lint
log "golangci-lint"
run_golangci_lint

log "go vet"
go vet ./...

log "go test"
go test ./...

log "pkg60 evidence gap report self-test"
scripts/pkg60_logs_evidence_gap_report_selftest.sh

log "pkg72 evidence gate self-test"
scripts/pkg72_contextual_evidence_gate_selftest.sh

log "pkg69 evidence gate self-test"
scripts/pkg69_operational_evidence_gate_selftest.sh

log "pkg69 evidence bundle self-test"
scripts/pkg69_bundle_evidence_selftest.sh

log "pkg69 host evidence collector self-test"
scripts/pkg69_collect_host_evidence_selftest.sh

log "pkg69 bundle gate runner self-test"
scripts/pkg69_run_evidence_gate_from_bundles_selftest.sh

log "pkg69 evidence gap report self-test"
scripts/pkg69_evidence_gap_report_selftest.sh

log "OK"
