#!/usr/bin/env bash
set -euo pipefail
umask 077

# Install as start.sh beside the user's run.sh.
base="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
binary="$base/bin/aiceberg_agent"
pid_file="$base/data/agent.pid"
[[ -x "$binary" && -x "$base/run.sh" && -d "$base/data" && -d "$base/logs" ]]

exec 9>>"$base/data/agent.start.lock"
flock -x 9

is_agent() {
  local pid="$1" executable
  [[ "$pid" =~ ^[1-9][0-9]*$ && -O "/proc/$pid" ]] || return 1
  executable="$(readlink -- "/proc/$pid/exe")" || return 1
  [[ "$executable" == "$binary" || "$executable" == "$binary (deleted)" ]]
}

write_pid() {
  local temporary
  temporary="$(mktemp "$pid_file.XXXXXXXX")"
  printf '%s\n' "$1" >"$temporary"
  mv -fT -- "$temporary" "$pid_file"
}

# Reconcile a missing or stale PID file with the actual executable.
running=()
while IFS= read -r pid; do
  if is_agent "$pid"; then
    running+=("$pid")
  fi
done < <(pgrep -x aiceberg_agent || true)
case "${#running[@]}" in
  0) ;;
  1)
    if [[ ! -f "$pid_file" || "$(<"$pid_file")" != "${running[0]}" ]]; then
      write_pid "${running[0]}"
    fi
    exit 0
    ;;
  *)
    printf 'Encontradas várias instâncias do Agente nesta instalação.\n' >&2
    exit 1
    ;;
esac

if [[ -f "$pid_file" ]]; then
  pid="$(<"$pid_file")"
  if [[ "$pid" =~ ^[1-9][0-9]*$ && -O "/proc/$pid" ]] &&
      grep -Fzxq -- "$base/run.sh" "/proc/$pid/cmdline" 2>/dev/null; then
    printf 'A inicialização anterior do Agente ainda está em andamento.\n' >&2
    exit 1
  fi
fi

nohup "$base/run.sh" >>"$base/logs/agent.stdout.log" 2>>"$base/logs/agent.stderr.log" </dev/null 9>&- &
pid=$!
write_pid "$pid"
# The launcher sources the environment before replacing itself with the Agent.
for ((attempt = 0; attempt < 50; attempt++)); do
  if is_agent "$pid"; then
    exit 0
  fi
  kill -0 "$pid" 2>/dev/null || break
  sleep 0.1
done
printf 'O iniciador não confirmou a execução do Agente.\n' >&2
exit 1
