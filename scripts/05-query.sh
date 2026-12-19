#!/usr/bin/env bash
# Run the query set against one engine. check = one pass that must be all ok;
# warm = 2 untimed passes then 30 shuffled rounds; cold = 10 rounds, each query
# after a restart and a page-cache drop.
# Usage: 05-query.sh es|loki|oo check|warm|cold
# Optional: VARIANT=name (writes <engine>-<phase>-<name>.csv), QUERIES=file, WARMUP=n
set -euo pipefail
cd "$(dirname "$0")/.."
source infra/common.sh
e=$1; phase=$2; L=$(pub lg)
name="$e-$phase${VARIANT:+-$VARIANT}"
qfile=${QUERIES:-queries.json}
stamp=$(code_stamp)
case $phase in
  check) args="-phase warm -warmup 0 -rounds 1" ;;
  warm) args="-phase warm -warmup ${WARMUP:-2} -rounds ${ROUNDS:-30}" ;;
  cold) args="-phase cold -rounds ${COLD_ROUNDS:-10} -reset 'ssh root@$(priv $e) /opt/logbench/engines/cold-reset.sh $e'" ;;
esac
remote_job "$L" "$name" 21600 "cd /opt/logbench && set -a && source oo.env && set +a && OO_USER=\$ZO_ROOT_USER_EMAIL OO_PASS=\$ZO_ROOT_USER_PASSWORD CODE_STAMP=$stamp bin/query -engine $e -url $(engine_url $e) -expected out/expected.json -queries $qfile $args -out out/$name.csv"
pull "$L" "$name.csv"; pull "$L" "$name.log"
if grep -q ',false,' "results/raw/$name.csv"; then echo "WRONG ANSWERS in $name:"; grep ',false,' "results/raw/$name.csv" | head; exit 1; fi
echo "$name: all answers match expected.json"
