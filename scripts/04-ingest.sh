#!/usr/bin/env bash
# Ingest the dataset into one engine, sample CPU/RAM, flush, wait until the data
# directory stops changing, sample idle, and record disk use and engine settings.
# Usage: 04-ingest.sh es|loki|oo
set -euo pipefail
cd "$(dirname "$0")/.."
source infra/common.sh
e=$1; E=$(pub $e); L=$(pub lg)
stamp=$(code_stamp)
case $e in es) data=/data/es;; loki) data=/data/loki;; oo) data=/data/oo;; esac

cg=$(on "$E" "echo /sys/fs/cgroup/system.slice/docker-\$(docker inspect -f '{{.Id}}' $e).scope")
on "$E" "mkdir -p /opt/logbench/out; setsid nohup /opt/logbench/sample -cgroup $cg -out /opt/logbench/out/$e-ingest-engine.csv >/dev/null 2>&1 < /dev/null & echo \$! > /opt/logbench/out/$e-sampler.pid"
on "$L" "mkdir -p /opt/logbench/out; setsid nohup /opt/logbench/bin/sample -out /opt/logbench/out/$e-ingest-loadgen.csv >/dev/null 2>&1 < /dev/null & echo \$! > /opt/logbench/out/lg-sampler.pid"
sleep 15  # baseline before the first request

remote_job "$L" "$e-load" 14400 "cd /opt/logbench && set -a && source oo.env && set +a && OO_USER=\$ZO_ROOT_USER_EMAIL OO_PASS=\$ZO_ROOT_USER_PASSWORD CODE_STAMP=$stamp bin/load -engine $e -url $(engine_url $e) -file /data/dataset.ndjson -expected out/expected.json -out out/$e-ingest.json"
on "$L" "pkill -f 'bin/sample -out /opt/logbench/out/$e-ingest-loadgen.csv'"

case $e in
  es) on "$E" "curl -s -XPOST localhost:9200/logs-nginx-default/_refresh; echo; curl -s -XPOST localhost:9200/logs-nginx-default/_flush; echo" ;;
  loki) on "$E" "curl -s -XPOST localhost:3100/flush; echo flushed" ;;
  oo) : ;; # WAL becomes Parquet on its own timer (ZO_MAX_FILE_RETENTION_TIME)
esac

# Settle: at least 15 min, then until the data dir is unchanged for 5 min (max 60 min).
on "$E" "bash -s" > "results/raw/$e-settle.log" <<EOS
start=\$(date +%s); last=-1; stable=0
while :; do
  now=\$(date +%s); sz=\$(du -sb $data | cut -f1)
  echo "\$now \$sz"
  if [ "\$sz" = "\$last" ]; then stable=\$((stable+1)); else stable=0; fi
  last=\$sz
  if [ \$((now-start)) -ge 900 ] && [ \$stable -ge 10 ]; then break; fi
  if [ \$((now-start)) -ge 3600 ]; then echo "not stable after 60 min"; break; fi
  sleep 30
done
EOS
on "$E" "pkill -f 'out /opt/logbench/out/$e-ingest-engine.csv'"
on "$E" "timeout 180 /opt/logbench/sample -cgroup $cg -out /opt/logbench/out/$e-idle-engine.csv || true"

{
  echo "# du -sb $data and children after settle"
  on "$E" "du -sb $data; du -sb $data/* $data/*/* 2>/dev/null | sort -k2"
  case $e in
    es)
      on "$E" "curl -s 'localhost:9200/_cat/indices/.ds-logs-nginx-*?v&bytes=b&h=index,docs.count,store.size,pri.store.size'"
      on "$E" "curl -s 'localhost:9200/_cat/segments/.ds-logs-nginx-*?h=index' | wc -l | sed 's/^/segments: /'"
      on "$E" "curl -s 'localhost:9200/logs-nginx-default/_settings?include_defaults=true' | jq -c '.[] | {mode: (.settings.index.mode // .defaults.index.mode), source: (.settings.index.mapping.source.mode // .defaults.index.mapping.source.mode), codec: (.settings.index.codec // .defaults.index.codec), sort: (.settings.index.sort.field // .defaults.index.sort.field), refresh: (.settings.index.refresh_interval // .defaults.index.refresh_interval), shards: .settings.index.number_of_shards}'"
      on "$E" "echo; curl -s localhost:9200/_license | jq -c .license.type; curl -s localhost:9200 | jq -c .version"
      on "$E" "curl -s localhost:9200/_nodes/jvm | jq -c '.nodes[].jvm.mem.heap_max_in_bytes'"
      ;;
    loki)
      on "$E" "curl -s localhost:3100/loki/api/v1/status/buildinfo; echo"
      on "$E" "curl -s localhost:3100/config | grep -E 'chunk_encoding|chunk_target_size|max_chunk_age|chunk_idle_period|max_concurrent|split_queries_by_interval|cache_results|query_ingesters_within' | sed 's/^ *//' | sort -u"
      ;;
    oo)
      on "$E" "set -a; source /opt/logbench/oo.env; set +a; curl -s -u \"\$ZO_ROOT_USER_EMAIL:\$ZO_ROOT_USER_PASSWORD\" localhost:5080/config | jq -c '{version, commit_hash, build_date}'"
      on "$E" "set -a; source /opt/logbench/oo.env; set +a; curl -s -u \"\$ZO_ROOT_USER_EMAIL:\$ZO_ROOT_USER_PASSWORD\" localhost:5080/api/default/streams/nginx/schema?type=logs | jq -c '{stats, settings}'"
      ;;
  esac
  on "$E" "docker inspect -f '{{.Config.Image}} {{.Image}}' $e"
} > "results/raw/$e-disk.txt" 2>&1
pull "$E" "$e-ingest-engine.csv"; pull "$E" "$e-idle-engine.csv"
pull "$L" "$e-ingest-loadgen.csv"; pull "$L" "$e-ingest.json"; pull "$L" "$e-load.log"
cat "results/raw/$e-ingest.json"; head -3 "results/raw/$e-disk.txt"
