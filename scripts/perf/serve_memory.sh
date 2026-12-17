#!/usr/bin/env bash
# Sample an existing server without starting a vault or reading its credentials.
# Usage: bash scripts/perf/serve_memory.sh PID SECONDS [PPROF_PORT]
# For heap profiles, start the server with RHIZOME_PPROF_ADDR=127.0.0.1:6060
# and pass 6060. Each endpoint snapshot forces GC, so time latency separately.
set -euo pipefail
umask 077
pid=${1:-}
duration=${2:-}
port=${3:-}
if [[ $# -lt 2 || $# -gt 3 || ! $pid =~ ^[1-9][0-9]*$ || ! $duration =~ ^[1-9][0-9]*$ ]]; then
    echo "Usage: $0 PID SECONDS [PPROF_PORT]" >&2
    exit 2
fi
if [[ -n $port ]]; then
    if [[ ! $port =~ ^[1-9][0-9]{0,4}$ ]] || (( port > 65535 )) ||
       ! lsof -nP -a -p "$pid" -iTCP@"127.0.0.1:$port" -sTCP:LISTEN >/dev/null; then
        echo "Expected PID $pid to listen on 127.0.0.1:$port" >&2
        exit 2
    fi
fi
out=$(mktemp -d "${TMPDIR:-/tmp}/rzm-memory.XXXXXXXX")
echo "$out"
echo "unix_seconds,rss_kib,cpu_percent" > "$out/process.csv"
snapshot() {
    local phase=$1
    if command -v vmmap >/dev/null; then
        vmmap -summary "$pid" > "$out/$phase.vmmap" || echo "vmmap unavailable for PID $pid" >&2
    fi
    if [[ -n $port ]]; then
        curl -q --noproxy '*' -fsS --max-time 30 "http://127.0.0.1:$port/debug/pprof/heap?gc=1" -o "$out/$phase.pb.gz"
        go tool pprof -top -inuse_space "$out/$phase.pb.gz" > "$out/$phase.txt"
    fi
}

snapshot before
start=$SECONDS
while (( SECONDS - start < duration )); do
    read -r rss cpu < <(LC_ALL=C ps -p "$pid" -o rss=,pcpu=) || {
        echo "PID $pid disappeared" >&2
        exit 1
    }
    echo "$(date +%s),$rss,$cpu" >> "$out/process.csv"
    sleep 1
done
snapshot after
if [[ -n $port ]]; then
    go tool pprof -top -alloc_space -base "$out/before.pb.gz" "$out/after.pb.gz" > "$out/allocations.txt"
fi
