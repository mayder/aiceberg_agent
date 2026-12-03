#!/usr/bin/env bash
set -euo pipefail

# Gera pacotes zip/tar.gz com binários e arquivos de serviço para cada OS/arch.
# Saída: dist/aiceberg-agent-<os>-<arch>.{tar.gz,zip}

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DIST="${AICEBERG_INSTALLERS_OUTPUT_DIR:-$ROOT/dist}"
BIN_NAME="aiceberg_agent"
LD_FLAGS="-s -w"
VERSION="$(sed -n 's/^const Version = "\([^"]*\)"/\1/p' "$ROOT/internal/common/version/version.go")"
SIGNING_REQUIRED="${AICEBERG_UPDATE_SIGNING_REQUIRED:-false}"
SIGNING_PRIVATE_KEY="${AICEBERG_UPDATE_SIGNING_PRIVATE_KEY:-}"
SIGNING_KEY_ID="${AICEBERG_UPDATE_SIGNING_KEY_ID:-aiceberg-agent-prod-v1}"

if [[ -e "$DIST" ]]; then
  echo "Diretório de saída já existe; preserve os pacotes anteriores e defina AICEBERG_INSTALLERS_OUTPUT_DIR com um caminho novo." >&2
  exit 1
fi
mkdir -p "$DIST"

write_unix_readme() {
  cat >"$1" <<'EOF'
AIceberg Agent - pacote standalone

Conteúdo:
- aiceberg_agent (binário)
- aiceberg-browser-probe (runner opcional de jornadas)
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
service/aiceberg-browser-probe.service. O instalador do Agente não inicia o runner.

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

build_unix() {
  local os="$1" arch="$2" ext="$3" svc="$4"
  local outdir="$DIST/aiceberg-agent-${os}-${arch}"
  mkdir -p "$outdir/service"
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
    cp "$ROOT/scripts/linux/aiceberg-browser-probe.service" "$outdir/service/"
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

echo "Building installers into $DIST"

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

if command -v sha256sum >/dev/null 2>&1; then
  (cd "$DIST" && sha256sum "${artifacts[@]##*/}" >SHA256SUMS)
else
  (cd "$DIST" && shasum -a 256 "${artifacts[@]##*/}" >SHA256SUMS)
fi

if [[ -n "$SIGNING_PRIVATE_KEY" ]]; then
  signer_args=(sign -private-key "$SIGNING_PRIVATE_KEY" -version "$VERSION" -key-id "$SIGNING_KEY_ID" -output "$DIST/UPDATE_SIGNATURES.json")
  for artifact in "${artifacts[@]}"; do
    signer_args+=(-artifact "$artifact")
  done
  go run "$ROOT/cmd/update-signer" "${signer_args[@]}"
elif [[ "$SIGNING_REQUIRED" == "true" ]]; then
  echo "AICEBERG_UPDATE_SIGNING_PRIVATE_KEY é obrigatório para release assinada." >&2
  exit 1
fi

echo "Done. Files in dist/:"
ls -1 "$DIST"
