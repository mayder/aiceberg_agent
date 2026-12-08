#!/usr/bin/env bash
set -euo pipefail

# Gera pacotes zip/tar.gz com binários e arquivos de serviço para cada OS/arch.
# Saída: dist/aiceberg-agent-<os>-<arch>.{tar.gz,zip}

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUTPUT="${AICEBERG_INSTALLERS_OUTPUT_DIR:-$ROOT/dist}"
OUTPUT="${OUTPUT%/}"
BIN_NAME="aiceberg_agent"
LD_FLAGS="-s -w"
VERSION="$(sed -n 's/^const Version = "\([^"]*\)"/\1/p' "$ROOT/internal/common/version/version.go")"
SIGNING_REQUIRED="${AICEBERG_UPDATE_SIGNING_REQUIRED:-false}"
SIGNING_PRIVATE_KEY="${AICEBERG_UPDATE_SIGNING_PRIVATE_KEY:-}"
SIGNING_KEY_ID="${AICEBERG_UPDATE_SIGNING_KEY_ID:-aiceberg-agent-prod-v1}"

if [[ -z "$OUTPUT" || -e "$OUTPUT" || -L "$OUTPUT" ]]; then
  echo "Diretório de saída já existe; preserve os pacotes anteriores e defina AICEBERG_INSTALLERS_OUTPUT_DIR com um caminho novo." >&2
  exit 1
fi
if [[ "$SIGNING_REQUIRED" == "true" && -z "$SIGNING_PRIVATE_KEY" ]]; then
  echo "AICEBERG_UPDATE_SIGNING_PRIVATE_KEY é obrigatório para release assinada." >&2
  exit 1
fi
if [[ -n "$SIGNING_PRIVATE_KEY" && ( ! -f "$SIGNING_PRIVATE_KEY" || ! -r "$SIGNING_PRIVATE_KEY" ) ]]; then
  echo "O arquivo da chave de assinatura não está disponível para leitura." >&2
  exit 1
fi
scratch="$(mktemp -d)"
staging=""
cleanup() {
  rm -rf -- "$scratch"
  if [[ -n "$staging" ]]; then
    rm -rf -- "$staging"
  fi
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
JMX_WORKER="aiceberg-jmx-probe.jar"
bash "$ROOT/scripts/build-jmx-probe.sh" "$scratch/$JMX_WORKER"

sha256_files() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$@"
  else
    shasum -a 256 "$@"
  fi
}

(cd "$scratch" && sha256_files "$JMX_WORKER" >"$JMX_WORKER.sha256")
if [[ "$SIGNING_REQUIRED" == "true" || -n "$SIGNING_PRIVATE_KEY" ]]; then
  env -u AICEBERG_JMX_GO_TEST_BINARY -u GOOS -u GOARCH CGO_ENABLED=1 \
    python3 "$ROOT/scripts/check-jmx-collector.py" --worker-jar "$scratch/$JMX_WORKER"
fi
parent="$(dirname -- "$OUTPUT")"
mkdir -p -- "$parent"
staging="$(mktemp -d "$parent/.aiceberg-installers.XXXXXXXX")"
DIST="$staging/payload"
mkdir -- "$DIST"

write_unix_readme() {
  cat >"$1" <<'EOF'
AIceberg Agent - pacote standalone

Conteúdo:
- aiceberg_agent (binário)
- aiceberg-browser-probe (runner opcional de jornadas)
- aiceberg-jmx-probe.jar e .sha256 (executor opcional JMX direto)
- agent.env.example (variáveis de ambiente)
- service (systemd ou launchd) para instalar como serviço

Passos resumidos:
1) Crie diretórios: sudo mkdir -p /usr/local/bin /var/lib/aiceberg && sudo mkdir -p /var/lib/aiceberg/data
2) Linux usa /usr/local/bin. No macOS use o instalador oficial em /Library/AIceberg.
3) Copie agent.env.example para /etc/aiceberg/agent.env e defina AGENT_TOKEN (e outras variáveis, se precisar). Garanta permissão 600.
4) Instale o serviço:
   - Linux (systemd): sudo cp service/aiceberg-agent.service /etc/systemd/system/ && sudo systemctl daemon-reload && sudo systemctl enable --now aiceberg-agent
   - macOS (launchd): sudo /bin/bash ./install.sh; configuração existente é preservada.
     Atualização remota exige AUTO_UPDATE_ENABLED=true, AUTO_UPDATE_TRUST_REQUIRED=true,
     AUTO_UPDATE_COMMAND=/Library/AIceberg/sbin/aiceberg-agent-update-launcher.sh,
     AUTO_UPDATE_DIR=/Library/AIceberg/data/updates e HEALTH_PORT=8081.
5) Verifique: curl http://localhost:8081/health (se HEALTH_PORT habilitado).

Para usar o runner de jornadas, instale o binário separadamente em uma conta
dedicada com Chrome ou Chromium gerenciado. Consulte a configuração com
aiceberg-browser-probe -help. No Linux, o pacote inclui a unidade opcional
service/aiceberg-browser-probe.service e os fontes da política SELinux
aiceberg_browser_probe.te e aiceberg_browser_probe.fc no mesmo diretório.
O instalador do Agente não inicia o runner nem instala a política.

Para usar JMX direto, provisione o JAR com acesso restrito ao serviço, Java 17+
e perfis de leitura TLS. O instalador não configura nem habilita esse executor.

  API de produção já é padrão: https://api.aiceberg.com.br (o agente adiciona `/v1/...`).
EOF
}

write_win_readme() {
  cat >"$1" <<'EOF'
AIceberg Agent - pacote standalone (Windows)

Conteúdo:
- agent.exe
- install-service.ps1 (cria o serviço)
- install.ps1 (instala tudo: copia binário, grava token/env, cria serviço)
- aiceberg-agent-update-launcher.ps1 (dispara auto-update em background)
- aiceberg-agent-apply-update.ps1 (aplica pacote, troca binário e reinicia serviço)
- LEIA-ME: defina AGENT_TOKEN (variável de ambiente do sistema) e paths opcionais; ou crie C:\ProgramData\AIceberg\agent.token e sete AGENT_TOKEN_PATH.

Passos resumidos (PowerShell como Admin):
1) (Recomendado) Rodar instalador automático:
   powershell -ExecutionPolicy Bypass -File .\install.ps1 -Token SEU_TOKEN_AQUI
   (isso copia o binário, grava token/env e cria o serviço)
2) Ou manual:
   - Copie agent.exe para "C:\Program Files\AIceberg\agent"
   - Crie dados: mkdir C:\ProgramData\AIceberg
   - setx /M AGENT_TOKEN_PATH C:\ProgramData\AIceberg\agent.token
   - echo -n SEU_TOKEN_AQUI > C:\ProgramData\AIceberg\agent.token
   - Execute: .\install-service.ps1 -BinPath "C:\Program Files\AIceberg\agent\agent.exe"
3) Verifique: sc.exe query AIcebergAgent ou Event Viewer (Application).

  API de produção já é padrão: https://api.aiceberg.com.br (o agente adiciona `/v1/...`).
EOF
}

verify_jmx_worker_in_archive() {
  local archive="$1" prefix="$2" member
  for member in "$JMX_WORKER" "$JMX_WORKER.sha256"; do
    if ! tar -xOzf "$archive" "$prefix/$member" | cmp -s "$scratch/$member" -; then
      echo "Artefato JMX ausente ou divergente em ${archive##*/}: $member" >&2
      return 1
    fi
  done
}

verify_browser_runner_in_archive() {
  local archive="$1" source="$2" os="$3" member
  local prefix="${source##*/}"
  local members=(aiceberg-browser-probe)
  if [[ "$os" == "linux" ]]; then
    members+=(service/aiceberg-browser-probe.service service/aiceberg_browser_probe.te service/aiceberg_browser_probe.fc)
  fi
  for member in "${members[@]}"; do
    if ! tar -xOzf "$archive" "$prefix/$member" | cmp -s "$source/$member" -; then
      echo "Artefato do runner ausente ou divergente em ${archive##*/}: $member" >&2
      return 1
    fi
  done
}

build_unix() {
  local os="$1" arch="$2" ext="$3" svc="$4"
  local outdir="$DIST/aiceberg-agent-${os}-${arch}"
  mkdir -p "$outdir/service"
  cp "$scratch/$JMX_WORKER" "$scratch/$JMX_WORKER.sha256" "$outdir/"
  GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build -ldflags "$LD_FLAGS" -o "$outdir/$BIN_NAME" "$ROOT/cmd/agent"
  GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build -ldflags "$LD_FLAGS" -o "$outdir/aiceberg-browser-probe" "$ROOT/cmd/browser-probe"
  cp "$ROOT/configs/agent.env.example" "$outdir/agent.env.example"
  if [[ -n "$svc" ]]; then
    cp "$ROOT/$svc" "$outdir/service/"
  fi
  if [[ "$os" == "linux" ]]; then
    GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build -ldflags "$LD_FLAGS" -o "$outdir/aiceberg-php-runtime-snapshot" "$ROOT/cmd/php-runtime-snapshot"
    GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build -ldflags "$LD_FLAGS" -o "$outdir/aiceberg-containerd-inventory" "$ROOT/cmd/containerd-inventory"
    cp "$ROOT/scripts/linux/install.sh" "$outdir/install.sh"
    cp "$ROOT/scripts/linux/aiceberg-php-runtime-snapshot.service" "$ROOT/scripts/linux/aiceberg-php-runtime-snapshot.timer" "$outdir/service/"
    cp "$ROOT/scripts/linux/aiceberg-browser-probe.service" \
       "$ROOT/scripts/linux/aiceberg_browser_probe.te" "$ROOT/scripts/linux/aiceberg_browser_probe.fc" \
       "$outdir/service/"
    cp "$ROOT/scripts/linux/aiceberg-docker-inventory-dpkg.py" "$ROOT/scripts/linux/aiceberg-docker-inventory-dpkg.service" "$outdir/service/"
    cp "$ROOT/scripts/linux/aiceberg-containerd-inventory.service" "$outdir/service/"
    cp "$ROOT/scripts/linux/aiceberg-agent-update-launcher.sh" "$outdir/service/aiceberg-agent-update-launcher.sh"
    cp "$ROOT/scripts/linux/aiceberg-agent-apply-update.sh" "$outdir/service/aiceberg-agent-apply-update.sh"
    chmod +x "$outdir/install.sh"
    chmod +x "$outdir/service/aiceberg-agent-update-launcher.sh" "$outdir/service/aiceberg-agent-apply-update.sh"
  fi
  if [[ "$os" == "darwin" ]]; then
    cp "$ROOT/scripts/macos/install.sh" "$outdir/install.sh"
    cp "$ROOT/scripts/macos/com.aiceberg.agent.plist" "$outdir/service/"
    cp "$ROOT/scripts/macos/aiceberg-agent-update-launcher.sh" "$outdir/service/"
    cp "$ROOT/scripts/macos/aiceberg-agent-apply-update.sh" "$outdir/service/"
    chmod +x "$outdir/install.sh" "$outdir/service/"*.sh
  fi
  write_unix_readme "$outdir/README_INSTALL.txt"
  (cd "$DIST" && COPYFILE_DISABLE=1 tar --no-xattrs -czf "aiceberg-agent-${os}-${arch}.${ext}" "aiceberg-agent-${os}-${arch}")
  verify_jmx_worker_in_archive "$outdir.$ext" "${outdir##*/}"
  verify_browser_runner_in_archive "$outdir.$ext" "$outdir" "$os"
}

build_windows() {
  local arch="$1"
  local outdir="$DIST/aiceberg-agent-windows-${arch}"
  mkdir -p "$outdir"
  GOOS=windows GOARCH="$arch" CGO_ENABLED=0 go build -ldflags "$LD_FLAGS" -o "$outdir/agent.exe" "$ROOT/cmd/agent"
  cp "$ROOT/scripts/windows/install-service.ps1" "$outdir/install-service.ps1"
  cp "$ROOT/scripts/windows/install.ps1" "$outdir/install.ps1"
  cp "$ROOT/scripts/windows/aiceberg-agent-update-launcher.ps1" "$outdir/aiceberg-agent-update-launcher.ps1"
  cp "$ROOT/scripts/windows/aiceberg-agent-apply-update.ps1" "$outdir/aiceberg-agent-apply-update.ps1"
  write_win_readme "$outdir/README_INSTALL.txt"
  (cd "$DIST" && zip -qr "aiceberg-agent-windows-${arch}.zip" "aiceberg-agent-windows-${arch}")
}

echo "Building installers for $OUTPUT"

build_unix "linux" "amd64" "tar.gz" "scripts/linux/aiceberg-agent.service"
build_unix "linux" "arm64" "tar.gz" "scripts/linux/aiceberg-agent.service"
build_unix "darwin" "amd64" "tar.gz" ""
build_unix "darwin" "arm64" "tar.gz" ""
build_windows "amd64"

artifacts=(
  "$DIST/aiceberg-agent-linux-amd64.tar.gz"
  "$DIST/aiceberg-agent-linux-arm64.tar.gz"
  "$DIST/aiceberg-agent-darwin-amd64.tar.gz"
  "$DIST/aiceberg-agent-darwin-arm64.tar.gz"
  "$DIST/aiceberg-agent-windows-amd64.zip"
)

(cd "$DIST" && sha256_files "${artifacts[@]##*/}" >SHA256SUMS)

if [[ -n "$SIGNING_PRIVATE_KEY" ]]; then
  signer_args=(sign -private-key "$SIGNING_PRIVATE_KEY" -version "$VERSION" -key-id "$SIGNING_KEY_ID" -output "$DIST/UPDATE_SIGNATURES.json")
  for artifact in "${artifacts[@]}"; do
    signer_args+=(-artifact "$artifact")
  done
  go run "$ROOT/cmd/update-signer" "${signer_args[@]}"
fi

python3 - "$DIST" "$OUTPUT" <<'PY'
import os
import sys

prepared, destination = sys.argv[1:]
if os.path.lexists(destination):
    raise SystemExit("O diretório de saída já existe. A candidata anterior foi preservada.")
os.rename(prepared, destination)
PY

echo "Done. Files in $OUTPUT:"
ls -1 -- "$OUTPUT"
