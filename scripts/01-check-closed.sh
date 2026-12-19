#!/usr/bin/env bash
# From outside the VPC, prove engine ports time out on every droplet (DROP, not
# REJECT) and SSH answers. Fails loudly if any engine port is reachable.
set -uo pipefail
cd "$(dirname "$0")/.."
source infra/common.sh
bad=0
for k in es loki oo lg; do
  ip=$(pub $k)
  for port in 9200 3100 5080 9096 5081; do
    timeout 5 bash -c "</dev/tcp/$ip/$port" 2>/dev/null; rc=$?
    if [ $rc -eq 124 ]; then echo "$k $ip:$port timeout (closed)"; else echo "$k $ip:$port REACHABLE or refused rc=$rc"; bad=1; fi
  done
  timeout 5 bash -c "</dev/tcp/$ip/22" && echo "$k $ip:22 open (expected)"
done
exit $bad
