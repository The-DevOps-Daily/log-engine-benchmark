#!/usr/bin/env bash
# Side check for the warm numbers: the warm phase repeats the same request_id
# 30 times, which a filter cache can serve. Here every request uses a request_id
# not queried before: 60 ids picked at fixed line numbers, the first 30 warm the
# engine (phase=warmup), the last 30 are timed (phase=fresh). Each id is used once,
# and a hit only counts if the returned document carries that request_id.
# Usage: IDSET=A|B 08-fresh-ids.sh es|loki|oo
set -euo pipefail
cd "$(dirname "$0")/.."
source infra/common.sh
e=$1; L=$(pub lg); set_name=${IDSET:-B}
out="results/raw/$e-fresh-ids-$set_name.csv"
[ -e "$out" ] && { echo "$out exists; ids in a set are only fresh once" >&2; exit 1; }
rsync -a -e "ssh ${SSH_OPTS[*]}" scripts/fresh-ids-remote.sh "root@$L:/opt/logbench/scripts/"
on "$L" "bash /opt/logbench/scripts/fresh-ids-remote.sh $e $(engine_url $e) $set_name" > "$out"
awk -F, '$2=="fresh"{print $4}' "$out" | sort -n | awk -v e="$e" '{a[NR]=$1} END{print e" fresh ids: n="NR" p50="(a[NR/2]+a[NR/2+1])/2" max="a[NR]}'
awk -F, 'NR>1 && $5<1{bad++} END{print "zero-hit rows: " bad+0}' "$out"
