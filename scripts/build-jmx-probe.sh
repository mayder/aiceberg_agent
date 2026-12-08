#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 ]]; then
  echo "Uso: $0 <caminho-do-jar>" >&2
  exit 1
fi

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
javac="${JAVA_HOME:+$JAVA_HOME/bin/}javac"
jar="${JAVA_HOME:+$JAVA_HOME/bin/}jar"
if ! command -v "$javac" >/dev/null || ! command -v "$jar" >/dev/null; then
  echo "Configure JAVA_HOME ou PATH com um JDK 17 ou mais recente." >&2
  exit 1
fi

scratch="$(mktemp -d)"
trap 'rm -rf -- "$scratch"' EXIT
classes="$scratch/classes"
mkdir "$classes"
sources=()
while IFS= read -r source; do
  sources+=("$source")
done < <(find "$root/integrations/jmx/src" -name '*.java' -type f | LC_ALL=C sort)

"$javac" -version >&2
"$javac" --release 17 -encoding UTF-8 -d "$classes" "${sources[@]}"
"$jar" --create --file "$scratch/probe.jar" --date=2020-01-01T00:00:00Z \
  --main-class com.aiceberg.jmxprobe.Main -C "$classes" com
install -m 0600 "$scratch/probe.jar" "$1"
