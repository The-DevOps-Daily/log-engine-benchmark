#!/usr/bin/env bash
# Generate the dataset on the load generator and keep its expected answers.
set -euo pipefail
cd "$(dirname "$0")/.."
source infra/common.sh
LINES=${LINES:-30000000}
remote_job "$(pub lg)" gen 3600 "mkdir -p /data && cd /opt/logbench && SECONDS=0 && bin/gen -lines $LINES -out /data/dataset.ndjson -expected out/expected.json; rc=\$?; echo gen_seconds=\$SECONDS; ls -l /data/dataset.ndjson; (exit \$rc)"
pull "$(pub lg)" expected.json
pull "$(pub lg)" gen.log
cat results/raw/expected.json
