# Shared settings for the infra and stage scripts. Sourced, not run.
STATE_DIR=${STATE_DIR:-$HOME/scratch/logbench}
REGION=${REGION:-fra1}
ENGINE_SIZE=${ENGINE_SIZE:-s-4vcpu-8gb}
LOADGEN_SIZE=${LOADGEN_SIZE:-s-2vcpu-4gb}
IMAGE=${IMAGE:-ubuntu-24-04-x64}
TAG=logbench
mkdir -p "$STATE_DIR"
SSH_OPTS=(-o StrictHostKeyChecking=accept-new -o UserKnownHostsFile="$STATE_DIR/known_hosts" -o ConnectTimeout=10 -o ServerAliveInterval=30)
[ -f "$STATE_DIR/state.env" ] && source "$STATE_DIR/state.env"
on() { local host=$1; shift; ssh "${SSH_OPTS[@]}" "root@$host" "$@"; }
pub() { local v="PUB_$1"; echo "${!v}"; }
priv() { local v="PRIV_$1"; echo "${!v}"; }
port() { case $1 in es) echo 9200;; loki) echo 3100;; oo) echo 5080;; esac; }
engine_url() { echo "http://$(priv $1):$(port $1)"; }
code_stamp() { (cd "$(dirname "${BASH_SOURCE[0]}")/.." && find cmd internal engines queries.json go.mod versions.env -type f | sort | xargs sha256sum | sha256sum | cut -c1-16); }
# Run a long command on a host detached from this SSH session and wait for it (max $3 seconds).
remote_job() { # host name maxsecs cmd
  local host=$1 name=$2 max=$3; shift 3
  printf '%s\necho $? > /opt/logbench/out/%s.rc\n' "$*" "$name" | on "$host" "mkdir -p /opt/logbench/out && rm -f /opt/logbench/out/$name.rc && cat > /opt/logbench/out/$name.sh"
  on "$host" "setsid nohup bash /opt/logbench/out/$name.sh > /opt/logbench/out/$name.log 2>&1 < /dev/null &"
  local waited=0
  until on "$host" test -f "/opt/logbench/out/$name.rc"; do
    sleep 20; waited=$((waited+20))
    if [ $waited -ge "$max" ]; then echo "$name: still running after $max s" >&2; return 1; fi
  done
  local rc; rc=$(on "$host" cat "/opt/logbench/out/$name.rc")
  on "$host" tail -5 "/opt/logbench/out/$name.log"
  return "$rc"
}
pull() { mkdir -p results/raw; rsync -a -e "ssh ${SSH_OPTS[*]}" "root@$1:/opt/logbench/out/$2" results/raw/; }
