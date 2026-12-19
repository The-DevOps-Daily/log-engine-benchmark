#!/usr/bin/env bash
# Cold start: stop the engine, drop the page cache, start it, wait until ready,
# and drop the page cache again so files read during startup are not warm.
set -euo pipefail
e=$1
docker stop -t 60 "$e" >/dev/null
sync; echo 3 > /proc/sys/vm/drop_caches
docker start "$e" >/dev/null
/opt/logbench/engines/ready.sh "$e"
sync; echo 3 > /proc/sys/vm/drop_caches
