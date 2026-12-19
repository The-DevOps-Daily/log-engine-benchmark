#!/usr/bin/env bash
# Runs on the load generator. Usage: spot-remote.sh es|loki|oo <engine url>
# Checks what the per-run checker does not: the total line count, that Q7
# returns the needle's own line, and that Q8 returns exactly the 100 newest
# checkout lines (full timestamp multiset, not just the endpoints).
set -euo pipefail
e=$1; url=$2
cd /opt/logbench
set -a; source oo.env; set +a
needle=$(jq -r .params.request_id out/expected.json)
[ -f out/q8-expected.txt ] || grep '"app":"checkout"' /data/dataset.ndjson | tail -100 | grep -o '"@timestamp":"[^"]*"' | cut -d'"' -f4 | sort > out/q8-expected.txt
oo() { curl -s --config <(printf 'user = "%s:%s"\n' "$ZO_ROOT_USER_EMAIL" "$ZO_ROOT_USER_PASSWORD") -H 'Content-Type: application/json' "$url/api/default/_search?type=logs&use_cache=false" -d "$1"; }
case $e in
  es)
    total=$(curl -s -H 'Content-Type: application/json' "$url/logs-nginx-default/_count" -d '{"query":{"range":{"@timestamp":{"gte":"2026-12-17T00:00:00Z","lt":"2026-12-18T00:00:00Z"}}}}' | jq .count)
    q7=$(curl -s -H 'Content-Type: application/json' "$url/logs-nginx-default/_search" -d "{\"size\":100,\"query\":{\"term\":{\"request_id\":\"$needle\"}}}" | jq -r '.hits.hits[]._source.request_id' | sort | uniq -c | tr -s ' ')
    curl -s -H 'Content-Type: application/json' "$url/logs-nginx-default/_search" -d '{"size":100,"sort":[{"@timestamp":"desc"}],"query":{"bool":{"filter":[{"range":{"@timestamp":{"gte":"2026-12-17T23:45:00Z","lt":"2026-12-18T00:00:00Z"}}},{"term":{"app":"checkout"}}]}}}' \
      | jq -r '.hits.hits[]._source["@timestamp"]' | sort > out/q8-$e.txt ;;
  loki)
    total=$(curl -s -G "$url/loki/api/v1/query" --data-urlencode 'query=sum(count_over_time({env="prod"}[24h]))' --data-urlencode time=2026-12-18T00:00:00Z | jq -r '.data.result[0].value[1]')
    q7=$(curl -s -G "$url/loki/api/v1/query_range" --data-urlencode "query={env=\"prod\"} |= \`$needle\`" --data-urlencode start=2026-12-17T00:00:00Z --data-urlencode end=2026-12-18T00:00:00Z --data-urlencode limit=100 \
      | jq -r '.data.result[].values[][1] | fromjson | .request_id' | sort | uniq -c | tr -s ' ')
    curl -s -G "$url/loki/api/v1/query_range" --data-urlencode 'query={app="checkout"}' --data-urlencode start=2026-12-17T23:45:00Z --data-urlencode end=2026-12-18T00:00:00Z --data-urlencode limit=100 --data-urlencode direction=backward \
      | jq -r '.data.result[].values[][1] | fromjson | .["@timestamp"]' | sort > out/q8-$e.txt ;;
  oo)
    total=$(oo '{"query":{"sql":"SELECT count(*) AS c FROM \"nginx\"","start_time":1797465600000000,"end_time":1797552000000000,"from":0,"size":1}}' | jq '.hits[0].c')
    q7=$(oo "{\"query\":{\"sql\":\"SELECT * FROM \\\"nginx\\\" WHERE request_id = '$needle'\",\"start_time\":1797465600000000,\"end_time\":1797552000000000,\"from\":0,\"size\":100}}" | jq -r '.hits[].request_id' | sort | uniq -c | tr -s ' ')
    oo '{"query":{"sql":"SELECT * FROM \"nginx\" WHERE app = '"'"'checkout'"'"' ORDER BY _timestamp DESC LIMIT 100","start_time":1797551100000000,"end_time":1797552000000000,"from":0,"size":100}}' \
      | jq -r '.hits[]._timestamp | . / 1000 | floor | (. / 1000 | strftime("%Y-%m-%dT%H:%M:%S")) + "." + ((. % 1000) | tostring | ("00" + .)[-3:]) + "Z"' | sort > out/q8-$e.txt ;;
esac
echo "$e total_lines=$total (expected $(jq .lines out/expected.json))"
echo "$e q7 request_ids returned:${q7} (needle $needle, expected $(jq .answers.q7_request_id.count out/expected.json) line)"
if cmp -s out/q8-expected.txt out/q8-$e.txt; then echo "$e q8: all 100 timestamps match"; else echo "$e q8: MISMATCH"; diff out/q8-expected.txt out/q8-$e.txt | head -5; fi
