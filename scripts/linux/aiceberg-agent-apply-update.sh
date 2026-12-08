#!/usr/bin/env bash
set -euo pipefail

timestamp() { date -u +"%Y-%m-%dT%H:%M:%SZ"; }
log() { printf '[%s] [apply] %s\n' "$(timestamp)" "$*"; }
fail() { log "ERROR: $*"; exit 1; }

UPDATE_FILE="${AICEBERG_UPDATE_FILE:-}"
UPDATE_VERSION="${AICEBERG_UPDATE_VERSION:-unknown}"
UPDATE_SHA="${AICEBERG_UPDATE_SHA256:-}"
SERVICE_NAME="${AICEBERG_UPDATE_SERVICE:-aiceberg-agent}"
BIN_DST="${AICEBERG_UPDATE_BIN_DST:-${AICEBERG_AGENT_BIN:-/usr/local/bin/aiceberg_agent}}"
AGENT_BIN="${AICEBERG_AGENT_BIN:-$BIN_DST}"
AGENT_ENV_FILE="${AICEBERG_AGENT_ENV_FILE:-/etc/aiceberg/agent.env}"
AGENT_PID_FILE="${AICEBERG_AGENT_PID_FILE:-/var/run/${SERVICE_NAME}.pid}"
AGENT_STDOUT_LOG="${AICEBERG_AGENT_STDOUT_LOG:-/var/log/aiceberg-agent.log}"
AGENT_HEALTH_URL="${AICEBERG_AGENT_HEALTH_URL:-}"
RESTART_COMMAND="${AICEBERG_UPDATE_RESTART_COMMAND:-}"
STATE_DIR="${AICEBERG_UPDATE_STATE_DIR:-/var/lib/aiceberg}"
LOG_FILE="${AICEBERG_UPDATE_LOG_FILE:-/var/log/aiceberg-agent-update.log}"
LOCK_FILE="${STATE_DIR}/update.lock"

verify_update_digest() {
  if [[ -z "$UPDATE_SHA" ]]; then
    return 0
  fi
  local normalized_sha got_sha
  normalized_sha="$(printf '%s' "$UPDATE_SHA" | tr '[:upper:]' '[:lower:]' | sed -E 's/^sha256://')"
  [[ "$normalized_sha" =~ ^[a-f0-9]{64}$ ]] || fail "sha256 informado tem formato inválido."
  got_sha="$(sha256sum < "$UPDATE_FILE")" || fail "não foi possível calcular o sha256 do pacote."
  got_sha="${got_sha%% *}"
  [[ "$got_sha" == "$normalized_sha" ]] || fail "sha256 do pacote não corresponde ao esperado."
}

prepare_update() {
  if [[ "${EUID:-$(id -u)}" -ne 0 ]]; then
    fail "este script precisa executar como root."
  fi

  mkdir -p "$STATE_DIR" "$(dirname "$LOG_FILE")"
  exec >>"$LOG_FILE" 2>&1

  log "start update version=${UPDATE_VERSION} file=${UPDATE_FILE}"

  if [[ -z "$UPDATE_FILE" ]]; then
    fail "AICEBERG_UPDATE_FILE não informado."
  fi
  if [[ ! -f "$UPDATE_FILE" ]]; then
    fail "arquivo de update não encontrado: $UPDATE_FILE"
  fi

  exec 9>"$LOCK_FILE"
  if ! flock -n 9; then
    log "outro update já está em execução; ignorando requisição."
    exit 0
  fi

  verify_update_digest
}

pid_alive() {
  local pid="${1:-}"
  [[ "$pid" =~ ^([2-9]|[1-9][0-9]+)$ ]] && kill -0 "$pid" 2>/dev/null
}

is_installed_agent() {
  local pid="$1"
  pid_alive "$pid" && [[ "/proc/$pid/exe" -ef "$BIN_DST" ]]
}

is_manual_agent() {
  local pid="$1" target="$2" running_bin
  pid_alive "$pid" || return 1
  running_bin="$(readlink "/proc/$pid/exe")" || return 1
  # The old process retains its executable after the atomic rename.
  [[ "$running_bin" == "$target" || "$running_bin" == "$target (deleted)" ]]
}

known_agent_running() {
  local pid=""
  if [[ -f "$AGENT_PID_FILE" ]]; then
    pid="$(cat "$AGENT_PID_FILE" 2>/dev/null || true)"
    if is_installed_agent "$pid"; then
      return 0
    fi
  fi
  if command -v pgrep >/dev/null 2>&1; then
    while IFS= read -r pid; do
      if is_installed_agent "$pid"; then
        return 0
      fi
    done < <(pgrep -x "$(basename "$BIN_DST")" || true)
  fi
  return 1
}

wait_agent_running() {
  local timeout="${1:-30}"
  local i
  for i in $(seq 1 "$timeout"); do
    if known_agent_running; then
      if [[ -n "$AGENT_HEALTH_URL" ]] && command -v curl >/dev/null 2>&1; then
        curl -fsS --max-time 2 "$AGENT_HEALTH_URL" >/dev/null 2>&1 && return 0
      else
        return 0
      fi
    fi
    sleep 1
  done
  return 1
}

restart_manual() {
  local target_bin="$AGENT_BIN"
  if [[ ! -x "$target_bin" && -x "$BIN_DST" ]]; then
    target_bin="$BIN_DST"
  fi
  if [[ ! -x "$target_bin" ]]; then
    log "restart manual indisponível: binário não executável ($target_bin)."
    return 1
  fi

  mkdir -p "$(dirname "$AGENT_PID_FILE")" "$(dirname "$AGENT_STDOUT_LOG")"

  if [[ -f "$AGENT_PID_FILE" ]]; then
    local old_pid="" resolved_bin
    resolved_bin="$(readlink -f "$target_bin")" || return 1
    old_pid="$(cat "$AGENT_PID_FILE" 2>/dev/null || true)"
    if is_manual_agent "$old_pid" "$resolved_bin"; then
      kill "$old_pid" 2>/dev/null || true
      for _ in $(seq 1 20); do
        if ! is_manual_agent "$old_pid" "$resolved_bin"; then
          break
        fi
        sleep 0.25
      done
      if is_manual_agent "$old_pid" "$resolved_bin"; then
        kill -9 "$old_pid" 2>/dev/null || true
      fi
    fi
    rm -f "$AGENT_PID_FILE" || true
  fi

  if [[ -f "$AGENT_ENV_FILE" ]]; then
    nohup env AGENT_ENV_FILE="$AGENT_ENV_FILE" "$target_bin" >>"$AGENT_STDOUT_LOG" 2>&1 < /dev/null 9>&- &
  else
    log "AGENT_ENV_FILE não encontrado em $AGENT_ENV_FILE; iniciando sem env file explícito."
    nohup "$target_bin" >>"$AGENT_STDOUT_LOG" 2>&1 < /dev/null 9>&- &
  fi
  local new_pid="$!"
  echo "$new_pid" > "$AGENT_PID_FILE"
  if ! wait_agent_running 20; then
    log "processo não permaneceu ativo após restart manual (pid=$new_pid)."
    return 1
  fi
  log "restart manual concluído pid=$new_pid bin=$target_bin"
  return 0
}

restart_agent() {
  local attempts=()

  if [[ -n "$RESTART_COMMAND" ]]; then
    if /bin/sh -c "$RESTART_COMMAND" && wait_agent_running 30; then
      log "restart via comando customizado concluído."
      return 0
    fi
    log "falha no restart via comando customizado ou confirmação de processo."
    return 1
  fi

  if command -v systemctl >/dev/null 2>&1; then
    attempts+=("systemctl")
    if systemctl restart "$SERVICE_NAME" && wait_agent_running 30; then
      log "restart via systemctl concluído."
      return 0
    fi
    log "falha no restart via systemctl para $SERVICE_NAME."
  fi

  if command -v service >/dev/null 2>&1; then
    attempts+=("service")
    if service "$SERVICE_NAME" restart && wait_agent_running 30; then
      log "restart via service concluído."
      return 0
    fi
    log "falha no restart via service para $SERVICE_NAME."
  fi

  attempts+=("manual")
  if restart_manual; then
    return 0
  fi

  log "todas as tentativas de restart falharam (${attempts[*]})."
  return 1
}

apply_update() {
  tmpdir="$(mktemp -d)"
  trap 'rm -rf "$tmpdir"' EXIT

  case "$UPDATE_FILE" in
    *.tar.gz|*.tgz)
      tar -xzf "$UPDATE_FILE" -C "$tmpdir"
      ;;
    *.zip)
      if ! command -v unzip >/dev/null 2>&1; then
        fail "arquivo zip recebido, mas unzip não está instalado."
      fi
      unzip -q "$UPDATE_FILE" -d "$tmpdir"
      ;;
    *)
      fail "formato de pacote não suportado: $UPDATE_FILE"
      ;;
  esac

  bin_src="$(find "$tmpdir" -type f -name aiceberg_agent | head -n1 || true)"
  if [[ -z "$bin_src" ]]; then
    fail "binário aiceberg_agent não encontrado no pacote."
  fi

  backup=""
  if [[ -f "$BIN_DST" ]]; then
    backup="${BIN_DST}.bak.$(date +%Y%m%d%H%M%S)"
    cp -f "$BIN_DST" "$backup"
    chmod 0755 "$backup" || true
  fi

  install -m 0755 "$bin_src" "${BIN_DST}.new"
  mv -f "${BIN_DST}.new" "$BIN_DST"

  if ! restart_agent; then
    log "falha ao reiniciar serviço $SERVICE_NAME; tentando rollback."
    if [[ -n "$backup" && -f "$backup" ]]; then
      install -m 0755 "$backup" "${BIN_DST}.new"
      mv -f "${BIN_DST}.new" "$BIN_DST"
      if restart_agent; then
        log "rollback confirmado com o binário anterior."
      else
        log "binário anterior restaurado, mas seu reinício não foi confirmado."
      fi
    fi
    fail "reinício falhou."
  fi

  log "update concluído com sucesso version=${UPDATE_VERSION} bin=${BIN_DST}"
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  prepare_update
  apply_update
fi
