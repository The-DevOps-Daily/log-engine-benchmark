#!/usr/bin/env bash
# Copy the repo to every droplet, build the Go tools on the load generator, give
# the load generator SSH access to the engines (for cold restarts), start the engines.
set -euo pipefail
cd "$(dirname "$0")/.."
source infra/common.sh
: "${OO_ENV:?path to the filled oo.env}"
GO_VERSION=${GO_VERSION:-1.27.5}
for k in es loki oo lg; do
  until on "$(pub $k)" test -f /var/lib/logbench-ready; do sleep 10; done
  rsync -a --delete -e "ssh ${SSH_OPTS[*]}" --exclude .git --exclude results ./ "root@$(pub $k):/opt/logbench/"
  rsync -a -e "ssh ${SSH_OPTS[*]}" --chmod=600 "$OO_ENV" "root@$(pub $k):/opt/logbench/oo.env"
done
on "$(pub lg)" bash -s <<EOS
set -e
if [ ! -x /usr/local/go/bin/go ]; then
  curl -fsSL https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz | tar -C /usr/local -xz
fi
cd /opt/logbench && export PATH=\$PATH:/usr/local/go/bin
go mod tidy && mkdir -p bin && for c in gen load query sample; do go build -o bin/\$c ./cmd/\$c; done
[ -f /root/.ssh/id_ed25519 ] || ssh-keygen -q -t ed25519 -N '' -f /root/.ssh/id_ed25519
EOS
lgkey=$(on "$(pub lg)" cat /root/.ssh/id_ed25519.pub)
for e in es loki oo; do
  on "$(pub $e)" "grep -qF '$lgkey' /root/.ssh/authorized_keys || echo '$lgkey' >> /root/.ssh/authorized_keys"
  on "$(pub lg)" "ssh -o StrictHostKeyChecking=accept-new root@$(priv $e) true"
done
on "$(pub lg)" "for ip in $(priv es) $(priv loki) $(priv oo); do scp -q /opt/logbench/bin/sample root@\$ip:/opt/logbench/sample; done"
for e in es loki oo; do
  on "$(pub $e)" "docker inspect $e >/dev/null 2>&1 || /opt/logbench/engines/start.sh $e"
done
on "$(pub es)" "curl -s -XPUT localhost:9200/_component_template/logs@custom -H 'Content-Type: application/json' --data @/opt/logbench/engines/elasticsearch/logs-custom.json"
echo; echo provisioned
