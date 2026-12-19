#!/usr/bin/env bash
# Start one engine with its recommended single-node setup. Runs on the engine droplet.
# Usage: start.sh es|loki|oo
set -euo pipefail
cd /opt/logbench
source ./versions.env
e=$1
case $e in
  es)
    mkdir -p /data/es && chown 1000:0 /data/es
    docker run -d --name es --network host --restart no \
      --ulimit nofile=65535:65535 --ulimit memlock=-1:-1 \
      -e discovery.type=single-node -e xpack.security.enabled=false -e cluster.name=logbench \
      -v /data/es:/usr/share/elasticsearch/data "$ES_IMAGE"
    ;;
  loki)
    mkdir -p /data/loki && chown 10001:10001 /data/loki
    docker run -d --name loki --network host --restart no \
      -v /opt/logbench/engines/loki/loki.yaml:/etc/loki/config.yaml:ro \
      -v /data/loki:/loki "$LOKI_IMAGE" -config.file=/etc/loki/config.yaml
    ;;
  oo)
    mkdir -p /data/oo
    docker run -d --name oo --network host --restart no \
      --env-file /opt/logbench/oo.env -v /data/oo:/data "$OO_IMAGE"
    ;;
esac
/opt/logbench/engines/ready.sh "$e"
