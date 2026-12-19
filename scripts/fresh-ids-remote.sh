#!/usr/bin/env bash
# Runs on the load generator. Usage: fresh-ids-remote.sh es|loki|oo <engine url> <set: A|B>
# Set A takes lines where NR % 499979 == 0, set B where NR % 499979 == 249989.
set -euo pipefail
e=$1; url=$2; set_name=$3
cd /opt/logbench
case $set_name in A) off=0 ;; B) off=249989 ;; *) echo "set must be A or B" >&2; exit 1 ;; esac
ids=out/fresh-ids-$set_name.txt
[ -f "$ids" ] || awk -v o="$off" 'NR % 499979 == o' /data/dataset.ndjson | grep -o '"request_id":"[0-9a-f]*"' | cut -d'"' -f4 | head -60 > "$ids"
set -a; source oo.env; set +a
start=2026-12-17T00:00:00Z; end=2026-12-18T00:00:00Z
echo "engine,phase,request_id,ms,hits"
n=0
while read -r id; do
  n=$((n + 1)); ph=fresh; [ "$n" -le 30 ] && ph=warmup
  case $e in
    es)
      body=$(jq -nc --arg id "$id" --arg s "$start" --arg t "$end" \
        '{size:100, query:{bool:{filter:[{range:{"@timestamp":{gte:$s, lt:$t}}}, {term:{request_id:$id}}]}}}')
      out=$(curl -s -w ' %{time_total}' -H 'Content-Type: application/json' "$url/logs-nginx-default/_search?request_cache=false" -d "$body")
      hits=$(echo "${out% *}" | jq --arg id "$id" '[.hits.hits[]._source | select(.request_id == $id)] | length') ;;
    loki)
      out=$(curl -s -w ' %{time_total}' -G "$url/loki/api/v1/query_range" --data-urlencode "query={env=\"prod\"} |= \`$id\`" \
        --data-urlencode "start=$start" --data-urlencode "end=$end" --data-urlencode limit=100 --data-urlencode direction=backward)
      hits=$(echo "${out% *}" | jq --arg id "$id" '[.data.result[].values[][1] | fromjson | select(.request_id == $id)] | length') ;;
    oo)
      body=$(jq -nc --arg id "$id" \
        '{query:{sql:("SELECT * FROM \"nginx\" WHERE request_id = '"'"'" + $id + "'"'"'"), start_time:1797465600000000, end_time:1797552000000000, from:0, size:100}}')
      out=$(curl -s -w ' %{time_total}' --config <(printf 'user = "%s:%s"\n' "$ZO_ROOT_USER_EMAIL" "$ZO_ROOT_USER_PASSWORD") \
        -H 'Content-Type: application/json' "$url/api/default/_search?type=logs&use_cache=false" -d "$body")
      hits=$(echo "${out% *}" | jq --arg id "$id" '[.hits[] | select(.request_id == $id)] | length') ;;
  esac
  echo "$e,$ph,$id,$(awk -v t="${out##* }" 'BEGIN{printf "%.1f", t*1000}'),$hits"
done < "$ids"
