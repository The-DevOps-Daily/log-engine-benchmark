#!/usr/bin/env bash
# Wait until the engine answers its readiness check (max 5 min).
set -uo pipefail
e=$1
for _ in $(seq 1 300); do
  case $e in
    es) curl -fs 'localhost:9200/_cluster/health?wait_for_status=green&timeout=1s' >/dev/null && exit 0 ;;
    loki) [ "$(curl -s localhost:3100/ready)" = "ready" ] && exit 0 ;;
    oo) curl -fs localhost:5080/healthz >/dev/null && exit 0 ;;
  esac
  sleep 1
done
echo "$e not ready after 300 s" >&2
exit 1
