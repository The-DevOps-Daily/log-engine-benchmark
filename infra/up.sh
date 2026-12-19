#!/usr/bin/env bash
# Create three equal engine droplets and one load generator in one VPC, then
# attach a firewall by droplet ID (SSH from ADMIN_IP only, everything from the VPC).
# Needs: doctl (authenticated), SSH_KEY_ID, ADMIN_IP.
set -euo pipefail
cd "$(dirname "$0")/.."
source infra/common.sh
: "${SSH_KEY_ID:?set SSH_KEY_ID (doctl compute ssh-key list)}"
: "${ADMIN_IP:?set ADMIN_IP to your public IP}"
VPC_ID=$(doctl vpcs list --format ID,Region,Default --no-header | awk -v r="$REGION" '$2==r && $3=="true"{print $1}')
VPC_CIDR=$(doctl vpcs get "$VPC_ID" --format IPRange --no-header)
export ADMIN_IP VPC_CIDR
envsubst '${ADMIN_IP} ${VPC_CIDR}' < infra/cloud-init.yaml > "$STATE_DIR/cloud-init.yaml"

create() { # name size
  doctl compute droplet create "$1" --region "$REGION" --size "$2" --image "$IMAGE" \
    --vpc-uuid "$VPC_ID" --ssh-keys "$SSH_KEY_ID" --tag-names "$TAG" \
    --user-data-file "$STATE_DIR/cloud-init.yaml" --wait --format ID --no-header
}
: > "$STATE_DIR/state.env"
ids=()
for e in es loki oo; do
  id=$(create "logbench-$e" "$ENGINE_SIZE"); ids+=("$id")
  echo "ID_$e=$id" >> "$STATE_DIR/state.env"
done
id=$(create logbench-loadgen "$LOADGEN_SIZE"); ids+=("$id")
echo "ID_lg=$id" >> "$STATE_DIR/state.env"

for k in es loki oo lg; do
  id=$(grep "^ID_$k=" "$STATE_DIR/state.env" | cut -d= -f2)
  echo "PUB_$k=$(doctl compute droplet get "$id" --format PublicIPv4 --no-header)" >> "$STATE_DIR/state.env"
  echo "PRIV_$k=$(doctl compute droplet get "$id" --format PrivateIPv4 --no-header)" >> "$STATE_DIR/state.env"
done

fw=$(doctl compute firewall create --name logbench-fw \
  --inbound-rules "protocol:tcp,ports:22,address:$ADMIN_IP/32 protocol:tcp,ports:all,address:$VPC_CIDR protocol:udp,ports:all,address:$VPC_CIDR protocol:icmp,address:$VPC_CIDR" \
  --outbound-rules "protocol:tcp,ports:all,address:0.0.0.0/0,address:::/0 protocol:udp,ports:all,address:0.0.0.0/0,address:::/0 protocol:icmp,address:0.0.0.0/0,address:::/0" \
  --droplet-ids "$(IFS=,; echo "${ids[*]}")" --format ID --no-header)
echo "FW_ID=$fw" >> "$STATE_DIR/state.env"
echo "VPC_CIDR=$VPC_CIDR" >> "$STATE_DIR/state.env"
date -u +CREATED_AT=%Y-%m-%dT%H:%M:%SZ >> "$STATE_DIR/state.env"
cat "$STATE_DIR/state.env"
