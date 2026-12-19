#!/usr/bin/env bash
# Identity checks the per-run checker does not make. Usage: 09-spot-check.sh es|loki|oo
set -euo pipefail
cd "$(dirname "$0")/.."
source infra/common.sh
e=$1; L=$(pub lg)
rsync -a -e "ssh ${SSH_OPTS[*]}" scripts/spot-remote.sh "root@$L:/opt/logbench/scripts/"
on "$L" "bash /opt/logbench/scripts/spot-remote.sh $e $(engine_url $e)" | tee "results/raw/$e-spot-check.txt"
