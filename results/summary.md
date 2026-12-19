# Results

Dataset: 30,000,000 lines, 12.25 GB raw NDJSON, seed 20261222, sha256 `21b881113813ad71…`, code stamp `0b6b44f839cca9f8`.

## Ingest, disk and resources

| | Elasticsearch | Loki | OpenObserve |
|---|---|---|---|
| Ingest time (s) | 913 | 269 | 137 |
| Lines/s | 32,863 | 111,732 | 219,307 |
| Raw MB/s | 13.4 | 45.6 | 89.6 |
| Request latency p50 / p95 / max (ms) | 1,862 / 3,531 / 116,419 | 554 / 885 / 1,512 | 323 / 697 / 2,967 |
| Disk when the settle loop ended, apparent size (GB) | 4.74 | 2.00 | 4.62 |
| Disk, final, allocated (GB) | 4.74 | 2.00 | 2.64 |
| Raw / final disk | 2.6x | 6.1x | 4.6x |
| Engine CPU during ingest, mean / p95 (cores of 4) | 3.67 / 3.97 | 3.30 / 3.67 | 3.91 / 3.98 |
| Anonymous memory during ingest, mean / peak (MiB) | 4,605 / 4,622 | 1,478 / 1,974 | 2,164 / 2,909 |
| Page cache charged to the engine, peak during ingest (MiB) | 2,710 | 5,821 | 2,284 |
| CPU idle, final (cores) | 0.009 | 0.014 | 0.005 |
| Anonymous memory idle, final, mean of 180 s (MiB) | 4,579 | 575 | 499 |
| Load generator CPU without steal, mean / p95 (cores of 2) | 0.12 / 0.26 | 1.03 / 1.37 | 0.50 / 0.88 |
| Retries / failed docs | 0 / 0 | 0 / 0 | 0 / 0 |
| Steal on the engine during ingest (%) | 3.8 | 2.2 | 2.8 |

Final disk breakdown: Elasticsearch indices 4.74 GB (measured 2026-12-19T02:22:56Z); Loki chunks 2.00 GB (measured 2026-12-19T02:22:56Z); OpenObserve db 0.01 GB, mmdb 0.06 GB, stream 2.57 GB (measured 2026-12-19T02:22:56Z).

## Warm queries (ms, p50 / p95, 30 runs each after 2 untimed passes)

| Query | Elasticsearch | Loki | OpenObserve | Fastest vs runner-up, rough 95% interval |
|---|---|---|---|---|
| q1_status_502 | 11.8 / 16.0 | 20,121.4 / 22,483.1 | 201.4 / 272.1 | Elasticsearch 17.08x [15.99-19.83] |
| q2_fulltext | 9.4 / 14.9 | 20,799.4 / 23,245.8 | 23.5 / 39.8 | Elasticsearch 2.51x [2.24-2.86] |
| q3_hour_count | 8.8 / 20.2 | 7,282.7 / 8,321.5 | 12.0 / 17.5 | Elasticsearch 1.37x [1.20-1.62] |
| q4_top_status | 1,576.4 / 1,763.2 | 38,909.2 / 46,087.7 | 663.0 / 854.1 | OpenObserve 2.38x [2.23-2.48] |
| q5_top_uris | 174.6 / 246.5 | 40,854.5 / 45,968.3 | 854.6 / 1,001.3 | Elasticsearch 4.89x [4.51-6.67] |
| q6_regex | 16.2 / 27.2 | 20,795.6 / 24,875.6 | 981.7 / 1,142.8 | Elasticsearch 60.62x [52.32-69.30] |
| q7_request_id | 11.6 / 20.4 | 18,821.8 / 22,693.8 | 65.5 / 98.6 | Elasticsearch 5.63x [5.11-6.29] |
| q8_checkout_tail | 47.9 / 74.4 | 35.5 / 54.1 | 41.3 / 55.5 | Loki 1.16x [1.07-1.26] |

## Cold queries (ms, p50 / max, 10 runs each; stop, drop page cache, start, wait for ready, drop page cache before every run)

| Query | Elasticsearch | Loki | OpenObserve | Fastest vs runner-up, rough 95% interval |
|---|---|---|---|---|
| q1_status_502 | 398.4 / 485.9 | 21,138.7 / 23,673.2 | 422.2 / 703.3 | Elasticsearch 1.06x [0.94-1.45] (cannot tell) |
| q2_fulltext | 420.2 / 600.8 | 22,240.2 / 24,349.9 | 247.9 / 434.7 | OpenObserve 1.70x [1.38-2.29] |
| q3_hour_count | 458.6 / 561.8 | 4,333.9 / 6,025.4 | 132.7 / 674.8 | OpenObserve 3.46x [2.85-3.89] |
| q4_top_status | 2,067.3 / 2,617.2 | 41,398.9 / 43,318.9 | 1,035.3 / 1,483.7 | OpenObserve 2.00x [1.76-2.22] |
| q5_top_uris | 1,107.7 / 1,420.7 | 42,399.0 / 46,626.5 | 1,227.8 / 2,077.8 | Elasticsearch 1.11x [0.98-1.19] (cannot tell) |
| q6_regex | 622.6 / 784.8 | 21,648.3 / 24,430.4 | 1,323.7 / 1,515.0 | Elasticsearch 2.13x [1.88-2.30] |
| q7_request_id | 578.7 / 789.5 | 20,406.5 / 21,529.2 | 333.6 / 576.4 | OpenObserve 1.73x [1.42-2.09] |
| q8_checkout_tail | 695.8 / 898.4 | 80.1 / 197.8 | 197.4 / 222.3 | Loki 2.46x [1.87-2.66] |

## Method checks

- Elasticsearch: worst warm drift (median of last 10 rounds / first 10) 0.51 on q5_top_uris; highest warm CV 0.68 on q7_request_id; cold reset (stop, drop, start, ready, drop) median of all 80 resets 54.8 s; idle anonymous memory first/last sample 4,579/4,579 MiB.
- Loki: worst warm drift (median of last 10 rounds / first 10) 2.13 on q3_hour_count; highest warm CV 0.35 on q3_hour_count; cold reset (stop, drop, start, ready, drop) median of all 80 resets 19.2 s; idle anonymous memory first/last sample 898/246 MiB.
- OpenObserve: worst warm drift (median of last 10 rounds / first 10) 0.88 on q1_status_502; highest warm CV 0.32 on q2_fulltext; cold reset (stop, drop, start, ready, drop) median of all 80 resets 6.0 s; idle anonymous memory first/last sample 499/499 MiB.

## Side checks (separate runs, not in the tables above)

| Run | Query | p50 (ms) | p95 or max (ms) | Main run p50 (ms) |
|---|---|---|---|---|
| es-warm-warmup10 | q1_status_502 | 9.4 | 16.2 | 11.8 |
| es-warm-warmup10 | q2_fulltext | 8.4 | 11.3 | 9.4 |
| es-warm-warmup10 | q3_hour_count | 9.2 | 25.7 | 8.8 |
| es-warm-warmup10 | q4_top_status | 1,216.5 | 1,354.0 | 1,576.4 |
| es-warm-warmup10 | q5_top_uris | 96.8 | 156.3 | 174.6 |
| es-warm-warmup10 | q6_regex | 13.8 | 18.5 | 16.2 |
| es-warm-warmup10 | q7_request_id | 10.0 | 21.8 | 11.6 |
| es-warm-warmup10 | q8_checkout_tail | 47.9 | 72.0 | 47.9 |
| oo-warm-warmup10 | q1_status_502 | 218.6 | 289.0 | 201.4 |
| oo-warm-warmup10 | q2_fulltext | 27.3 | 48.2 | 23.5 |
| oo-warm-warmup10 | q3_hour_count | 13.4 | 23.1 | 12.0 |
| oo-warm-warmup10 | q4_top_status | 700.0 | 904.0 | 663.0 |
| oo-warm-warmup10 | q5_top_uris | 909.1 | 1,090.7 | 854.6 |
| oo-warm-warmup10 | q6_regex | 1,001.8 | 1,126.5 | 981.7 |
| oo-warm-warmup10 | q7_request_id | 70.5 | 115.0 | 65.5 |
| oo-warm-warmup10 | q8_checkout_tail | 46.0 | 73.4 | 41.3 |
| oo-warm-early | q1_status_502 | 240.1 | 347.5 | 201.4 |
| oo-warm-early | q2_fulltext | 93.7 | 185.4 | 23.5 |
| oo-warm-early | q3_hour_count | 14.9 | 27.7 | 12.0 |
| oo-warm-early | q4_top_status | 764.7 | 936.2 | 663.0 |
| oo-warm-early | q5_top_uris | 963.0 | 1,186.7 | 854.6 |
| oo-warm-early | q6_regex | 1,045.6 | 1,232.6 | 981.7 |
| oo-warm-early | q7_request_id | 132.2 | 193.2 | 65.5 |
| oo-warm-early | q8_checkout_tail | 61.2 | 104.0 | 41.3 |
| oo-cold-early | q1_status_502 | 498.3 | 655.7 | 422.2 |
| oo-cold-early | q2_fulltext | 280.4 | 353.1 | 247.9 |
| oo-cold-early | q3_hour_count | 134.0 | 147.8 | 132.7 |
| oo-cold-early | q4_top_status | 985.6 | 1,566.4 | 1,035.3 |
| oo-cold-early | q5_top_uris | 1,174.4 | 2,280.5 | 1,227.8 |
| oo-cold-early | q6_regex | 1,323.9 | 1,548.3 | 1,323.7 |
| oo-cold-early | q7_request_id | 362.9 | 582.4 | 333.6 |
| oo-cold-early | q8_checkout_tail | 230.9 | 450.1 | 197.4 |
| loki-warm-q2scoped | q2_fulltext | 3,152.7 | 3,444.4 | 20,799.4 |

## Fresh request_id lookups (30 ids never queried before, after 30 other fresh ids as warm-up)

| Engine | p50 (ms) | p95 (ms) | max (ms) | Warm q7 p50, same id repeated (ms) |
|---|---|---|---|---|
| Elasticsearch | 30.1 | 72.3 | 148.0 | 11.6 |
| Loki | 19,770.2 | 22,399.8 | 24,358.3 | 18,821.8 |
| OpenObserve | 63.1 | 74.6 | 105.3 | 65.5 |
