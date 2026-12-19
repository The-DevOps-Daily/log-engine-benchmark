#!/usr/bin/env bash
# After all query phases and at least 2 h after the last write (OpenObserve
# deletes merged-away files after ZO_COMPACT_DELETE_FILES_DELAY_MINUTES=120),
# record the final data-dir size and a fresh 180 s idle sample per engine.
set -euo pipefail
cd "$(dirname "$0")/.."
source infra/common.sh
for e in es loki oo; do
  E=$(pub $e)
  {
    date -u +"# %Y-%m-%dT%H:%M:%SZ final allocated bytes (du -s -B1) of /data/$e and children; apparent sizes prefixed"
    on "$E" "du -s -B1 /data/$e; du -s -B1 /data/$e/* 2>/dev/null; du -sb /data/$e /data/$e/* 2>/dev/null | sed 's/^/apparent /'"
    case $e in
      oo) on "$E" "set -a; source /opt/logbench/oo.env; set +a; curl -s --config <(printf 'user = \"%s:%s\"\\n' \"\$ZO_ROOT_USER_EMAIL\" \"\$ZO_ROOT_USER_PASSWORD\") localhost:5080/api/default/streams/nginx/schema?type=logs | jq -c .stats; du -s -B1 /data/oo/stream/files/default/*/* | sed 's/^/part /'; ls -l /data/oo/wal/logs/0/*/logs/ | sed 's/^/wal /'" ;;
      es) on "$E" "curl -s 'localhost:9200/_cat/indices/.ds-logs-nginx-*?bytes=b&h=docs.count,store.size'; curl -s 'localhost:9200/_cat/segments/.ds-logs-nginx-*?h=index' | wc -l | sed 's/^/segments: /'" ;;
      loki) : ;;
    esac
  } > "results/raw/$e-final-disk.txt" 2>&1 &
done
wait
for e in es loki oo; do
  E=$(pub $e)
  cg=$(on "$E" "echo /sys/fs/cgroup/system.slice/docker-\$(docker inspect -f '{{.Id}}' $e).scope")
  on "$E" "rm -f /opt/logbench/out/$e-final-idle-engine.csv; timeout 180 /opt/logbench/sample -cgroup $cg -out /opt/logbench/out/$e-final-idle-engine.csv || true" &
done
wait
for e in es loki oo; do pull "$(pub $e)" "$e-final-idle-engine.csv"; head -3 "results/raw/$e-final-disk.txt"; done
