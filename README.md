# OpenObserve vs Loki vs Elasticsearch on the same 30M log lines

This repo loads one seeded, synthetic nginx + app log dataset (30,000,000 lines, 12.25 GB of NDJSON) into
OpenObserve, Grafana Loki and Elasticsearch, each on its own equal DigitalOcean droplet, and measures ingest
rate, disk use, CPU and memory, and warm and cold latency for eight common log queries. Every answer from
every engine is checked against the answer the generator computed while it wrote the data, so a fast wrong
answer counts as a failure, not a win.

Write-up: [OpenObserve vs Loki vs Elasticsearch: 30M Logs, Measured](https://devops-daily.com/posts/openobserve-vs-loki-vs-elasticsearch)

Results of the published run: [`results/summary.md`](results/summary.md) (raw files in `results/raw/`).

## Run it

You need `doctl` (authenticated), an SSH key registered with DigitalOcean, and `rsync`, `jq`, `python3` on
your machine. The four droplets cost about $0.25 per hour together; the published run kept them up for
4 hours 17 minutes.

```bash
cp engines/openobserve/oo.env.example ~/oo.env   # set a strong ZO_ROOT_USER_PASSWORD (upper, lower, digit, symbol)
SSH_KEY_ID=<doctl ssh key id> ADMIN_IP=<your public IP> ./infra/up.sh   # 3 x s-4vcpu-8gb engines + s-2vcpu-4gb load generator, fra1
./scripts/01-check-closed.sh          # engine ports must time out from outside before anything starts
OO_ENV=~/oo.env ./scripts/02-provision.sh   # copy the repo, build the Go tools, start the three engines
./scripts/03-generate.sh              # 30M lines on the load generator + results/raw/expected.json
./scripts/04-ingest.sh es             # one engine at a time: ingest, flush, settle, idle sample, disk
./scripts/04-ingest.sh loki
./scripts/04-ingest.sh oo
for e in es loki oo; do ./scripts/05-query.sh $e check; done   # one pass; every answer must match
for e in es loki oo; do ./scripts/05-query.sh $e warm; done    # 2 untimed passes + 30 shuffled rounds
for e in es loki oo; do ./scripts/05-query.sh $e cold; done    # 10 rounds, restart + page-cache drop before every query
./scripts/09-spot-check.sh es         # total count, Q7 identity, Q8 full timestamp set (per engine)
IDSET=B ./scripts/08-fresh-ids.sh es  # 30 never-queried request_ids, after 30 others as warm-up (per engine)
./scripts/07-final-state.sh           # final disk (allocated bytes) and idle, at least 2 h after the last write
python3 scripts/06-report.py          # results/summary.md and results/summary.json
./infra/destroy.sh                    # deletes every droplet named logbench-* and the logbench-fw firewall
```

The scripts keep their state (IPs, IDs, known_hosts) in `~/scratch/logbench/`; set `STATE_DIR` to change it.

## What runs where

| Droplet | Size | Runs |
|---|---|---|
| `logbench-es` | `s-4vcpu-8gb` | Elasticsearch 9.6.0, single node, Docker, default heap (4 GB) |
| `logbench-loki` | `s-4vcpu-8gb` | Loki 3.7.11, single binary, filesystem storage, TSDB v13 |
| `logbench-oo` | `s-4vcpu-8gb` | OpenObserve v1.2.0, single node, local disk |
| `logbench-loadgen` | `s-2vcpu-4gb` | dataset, ingest client, query client |

All four sit in the default fra1 VPC. The firewall allows SSH from one address and everything from the VPC,
and every droplet also runs ufw with a default deny. The engines use host networking so ufw applies to them.

## What each file does

| File | Stage |
|---|---|
| `cmd/gen` | Writes the dataset with mulberry32 (seed 20261222) and the expected answer to every query. |
| `cmd/load` | Sends the dataset through each engine's native bulk API: Elasticsearch `_bulk`, Loki protobuf + snappy push, OpenObserve `_json`. 10,000 lines per request and 8 concurrent requests for every engine. |
| `cmd/query` | Runs `queries.json` warm or cold, shuffles the query order every round with a seeded generator, checks every answer and writes one CSV row per run. Refuses to write into an existing file. |
| `cmd/sample` | Samples the engine container's cgroup (CPU, anonymous memory, page cache) and host steal time once per second. |
| `queries.json` | The eight queries, written the way each engine's docs recommend. |
| `engines/` | Config for each engine. Every change from the vendor's single-node default is marked `bench:`. |
| `scripts/08-fresh-ids.sh`, `scripts/09-spot-check.sh` | Side checks: lookups of request IDs never queried before, and identity checks the per-run checker does not make. |
| `variants/` | Query variants run as separate, named side checks (Loki Q2 scoped to `{kind="app"}`). |
| `scripts/06-report.py` | Builds the tables, the bootstrap intervals and the drift check. Refuses to run on mixed dataset hashes, mixed code stamps or any wrong answer. |

## The dataset

24 hours (2026-12-17 UTC) of JSON log lines from four apps on six instances, with a daily traffic curve
that peaks at 15:00 UTC. 85% are nginx access lines (`remote_addr`, `request_method`, `uri`, `status`,
`body_bytes_sent`, `request_time`, `http_referer`, `http_user_agent`, `request_id`, `user_id`), 15% are app
lines (`level`, `message`, `request_id`, `user_id`). 330 distinct URIs with a Zipf distribution, 15 status
codes, a 32-hex `request_id` per request. It is generated, not copied from any real system.

## License

MIT
