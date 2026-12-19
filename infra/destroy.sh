#!/usr/bin/env bash
# Delete every droplet named logbench-* and the logbench-fw firewall, then show what is left.
set -euo pipefail
cd "$(dirname "$0")/.."
source infra/common.sh
doctl compute droplet list --format ID,Name --no-header | awk '$2 ~ /^logbench-/{print $1}' | while read -r id; do
  doctl compute droplet delete -f "$id" && echo "deleted droplet $id"
done
doctl compute firewall list --format ID,Name --no-header | awk '$2=="logbench-fw"{print $1}' | while read -r id; do
  doctl compute firewall delete -f "$id" && echo "deleted firewall $id"
done
sleep 5
echo "left:"; doctl compute droplet list --format ID,Name --no-header | grep logbench- || echo "  no logbench droplets"
doctl compute volume list --format ID,Name --no-header | grep logbench || echo "  no logbench volumes"
