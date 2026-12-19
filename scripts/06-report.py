#!/usr/bin/env python3
"""Build results/summary.md and results/summary.json from results/raw.

Refuses to run if the run files carry different dataset hashes or code stamps,
if a phase does not have every query for every round, if a final measurement
is missing, or if any timed query returned a wrong answer. Percentiles use
linear interpolation between closest ranks (the numpy default)."""
import csv
import json
import os
import random
import statistics
import sys

RAW = os.path.join(os.path.dirname(__file__), "..", "results", "raw")
OUT = os.path.join(os.path.dirname(__file__), "..", "results")
ENGINES = [("es", "Elasticsearch"), ("loki", "Loki"), ("oo", "OpenObserve")]
NAMES = dict(ENGINES)
QUERY_IDS = ["q1_status_502", "q2_fulltext", "q3_hour_count", "q4_top_status",
             "q5_top_uris", "q6_regex", "q7_request_id", "q8_checkout_tail"]
LOADGEN_CORES = 2
problems = []


def pct(xs, p):
    xs = sorted(xs)
    if not xs:
        return float("nan")
    k = (len(xs) - 1) * p
    lo = int(k)
    hi = min(lo + 1, len(xs) - 1)
    return xs[lo] + (xs[hi] - xs[lo]) * (k - lo)


def read_run(path):
    with open(path) as f:
        head = f.readline().strip()
        stamp = dict(kv.split("=", 1) for kv in head.lstrip("# ").split() if "=" in kv)
        rows = list(csv.DictReader(f))
    return stamp, rows


def samples(path, t0=None, t1=None):
    rows = []
    with open(path) as f:
        for r in csv.DictReader(f):
            t = int(r["unix_ms"]) / 1000
            if (t0 is None or t >= t0) and (t1 is None or t <= t1):
                rows.append({k: float(v) for k, v in r.items()})
    return rows


def boot_ratio(a, b, n=2000, seed=7):
    """Rough 95% bootstrap interval of median(b)/median(a). Treats runs as independent."""
    rnd = random.Random(seed)
    rs = sorted(statistics.median(rnd.choices(b, k=len(b))) / statistics.median(rnd.choices(a, k=len(a))) for _ in range(n))
    return rs[int(0.025 * n)], rs[int(0.975 * n)]


def load_phase(e, phase, sha, code_stamps, rounds_expected, file_suffix="", only=None):
    """Read one timed run, check its stamp and completeness, return {query: stats}."""
    name = f"{e}-{phase}{file_suffix}"
    path = os.path.join(RAW, f"{name}.csv")
    if not os.path.exists(path):
        problems.append(f"{name}: missing")
        return {}
    stamp, rows = read_run(path)
    if stamp.get("dataset_sha256") != sha:
        problems.append(f"{name}: dataset hash differs")
    if stamp.get("engine") != e:
        problems.append(f"{name}: header says engine={stamp.get('engine')}")
    code_stamps.add(stamp.get("code_stamp"))
    timed_phase = "warm" if phase in ("warm", "check") else "cold"
    data = {}
    seen = set()
    for r in rows:
        if r["phase"] == "warmup":
            continue
        if r["engine"] != e or r["phase"] != timed_phase:
            problems.append(f"{name}: unexpected row engine={r['engine']} phase={r['phase']}")
            continue
        key = (r["query"], r["round"])
        if key in seen:
            problems.append(f"{name}: duplicate {key}")
        seen.add(key)
        p = data.setdefault(r["query"], {"ms": [], "engine_ms": [], "rounds": [], "reset_ms": [], "wrong": 0})
        if r["ok"] != "true":
            p["wrong"] += 1
            problems.append(f"{name} {r['query']} round {r['round']}: {r['detail']}")
            continue
        p["ms"].append(float(r["ms"]))
        p["engine_ms"].append(float(r["engine_ms"]))
        p["rounds"].append(int(r["round"]))
        if r["reset_ms"] not in ("", "NaN"):
            p["reset_ms"].append(float(r["reset_ms"]))
    want = only or QUERY_IDS
    for qid in want:
        n = len(data.get(qid, {}).get("ms", []))
        if n != rounds_expected:
            problems.append(f"{name} {qid}: {n} runs, expected {rounds_expected}")
    out = {}
    for qid, p in data.items():
        ms = p["ms"]
        st = {"n": len(ms), "p50": pct(ms, 0.5), "p95": pct(ms, 0.95), "min": min(ms), "max": max(ms),
              "cv": statistics.stdev(ms) / statistics.mean(ms) if len(ms) > 1 else None,
              "engine_p50": pct(p["engine_ms"], 0.5), "_ms": ms}
        if timed_phase == "warm" and len(ms) >= 20:
            first = [m for m, rd in zip(ms, p["rounds"]) if rd < 10]
            last = [m for m, rd in zip(ms, p["rounds"]) if rd >= max(p["rounds"]) - 9]
            st["drift_last10_over_first10"] = statistics.median(last) / statistics.median(first)
        if p["reset_ms"]:
            st["reset_ms_p50"] = pct(p["reset_ms"], 0.5)
        out[qid] = st
    return out


def final_disk(e):
    path = os.path.join(RAW, f"{e}-final-disk.txt")
    if not os.path.exists(path):
        problems.append(f"{e}: no final disk measurement (run 07-final-state.sh)")
        return None, None, {}
    when, total, parts = None, None, {}
    for l in open(path):
        if l.startswith("#"):
            when = l.split()[1]
            continue
        p = l.split()
        if len(p) == 2 and p[0].isdigit():
            if p[1] == f"/data/{e}":
                total = int(p[0])
            elif p[1].startswith(f"/data/{e}/") and p[1].count("/") == 3:
                parts[p[1].rsplit("/", 1)[1]] = int(p[0])
    return when, total, parts


def main():
    exp = json.load(open(os.path.join(RAW, "expected.json")))
    sha = exp["dataset_sha256"]
    summary = {"dataset": {k: exp[k] for k in ("lines", "access_lines", "app_lines", "raw_bytes", "seed", "window_start",
                                               "window_end", "dataset_sha256", "distinct_uris")}, "engines": {}}
    code_stamps = set()
    rounds = {"check": 1, "warm": 30, "cold": 10}

    for e, _ in ENGINES:
        s = {}
        ing = json.load(open(os.path.join(RAW, f"{e}-ingest.json")))
        if ing["dataset_sha256"] != sha:
            problems.append(f"{e}: ingest dataset hash differs")
        if ing["lines"] != exp["lines"] or ing["failed_docs"] != 0:
            problems.append(f"{e}: ingest sent {ing['lines']} lines with {ing['failed_docs']} failures")
        code_stamps.add(ing["code_stamp"])
        t0, t1 = ing["started_unix"], ing["finished_unix"]
        eng = samples(os.path.join(RAW, f"{e}-ingest-engine.csv"), t0, t1)
        lg = samples(os.path.join(RAW, f"{e}-ingest-loadgen.csv"), t0, t1)
        # host busy time includes stolen time; take it out so client headroom is not understated
        lg_cores = [max(0.0, r["cpu_cores"] - r["steal_pct"] / 100 * LOADGEN_CORES) for r in lg]
        settle = [l.split() for l in open(os.path.join(RAW, f"{e}-settle.log")) if l[0].isdigit()]
        s["ingest"] = {
            "seconds": ing["seconds"], "lines_per_sec": ing["lines_per_sec"], "raw_mb_per_sec": ing["raw_mb_per_sec"],
            "retries": ing["retries"], "failed_docs": ing["failed_docs"],
            "batch_ms_p50": ing["batch_ms_p50"], "batch_ms_p95": ing["batch_ms_p95"], "batch_ms_max": ing["batch_ms_max"],
            "cpu_cores_mean": statistics.mean(r["cpu_cores"] for r in eng),
            "cpu_cores_p95": pct([r["cpu_cores"] for r in eng], 0.95),
            "anon_mb_mean": statistics.mean(r["anon_mb"] for r in eng), "anon_mb_peak": max(r["anon_mb"] for r in eng),
            "file_mb_peak": max(r["file_mb"] for r in eng),
            "steal_pct_mean": statistics.mean(r["steal_pct"] for r in eng),
            "loadgen_cpu_cores_mean": statistics.mean(lg_cores), "loadgen_cpu_cores_p95": pct(lg_cores, 0.95),
            "loadgen_steal_pct_mean": statistics.mean(r["steal_pct"] for r in lg),
            "samples": len(eng),
        }
        fidle_path = os.path.join(RAW, f"{e}-final-idle-engine.csv")
        if not os.path.exists(fidle_path):
            problems.append(f"{e}: no final idle sample (run 07-final-state.sh)")
            fidle = samples(os.path.join(RAW, f"{e}-idle-engine.csv"))
        else:
            fidle = samples(fidle_path)
        s["idle"] = {"cpu_cores_mean": statistics.mean(r["cpu_cores"] for r in fidle),
                     "anon_mb_mean": statistics.mean(r["anon_mb"] for r in fidle),
                     "file_mb_mean": statistics.mean(r["file_mb"] for r in fidle), "samples": len(fidle)}
        when, total, parts = final_disk(e)
        settle_bytes = int(settle[-1][1])
        total = total or settle_bytes
        s["disk"] = {"settle_bytes": settle_bytes, "settle_seconds": int(settle[-1][0]) - int(settle[0][0]),
                     "final_at": when, "bytes": total, "parts": parts, "raw_to_disk_ratio": exp["raw_bytes"] / total}
        s["queries"] = {}
        for phase in ("check", "warm", "cold"):
            for qid, st in load_phase(e, phase, sha, code_stamps, rounds[phase]).items():
                s["queries"].setdefault(qid, {})[phase] = st
        _, cold_rows = read_run(os.path.join(RAW, f"{e}-cold.csv"))
        s["reset_ms_all_p50"] = statistics.median(float(r["reset_ms"]) for r in cold_rows if r["reset_ms"] not in ("", "NaN"))
        s["idle"]["anon_mb_first_last"] = [fidle[0]["anon_mb"], fidle[-1]["anon_mb"]]
        summary["engines"][e] = s

    if len(code_stamps) != 1:
        problems.append(f"mixed code stamps: {code_stamps}")
    if problems:
        print("REFUSING TO REPORT:\n  " + "\n  ".join(problems[:40]))
        sys.exit(1)
    summary["code_stamp"] = code_stamps.pop()

    # Exploratory: can we tell the fastest engine from the runner-up?
    summary["separation"] = {}
    for phase in ("warm", "cold"):
        for qid in QUERY_IDS:
            meds = sorted((summary["engines"][e]["queries"][qid][phase]["p50"], e) for e, _ in ENGINES)
            a = summary["engines"][meds[0][1]]["queries"][qid][phase]["_ms"]
            b = summary["engines"][meds[1][1]]["queries"][qid][phase]["_ms"]
            lo, hi = boot_ratio(a, b)
            summary["separation"][f"{phase}/{qid}"] = {"fastest": meds[0][1], "runner_up": meds[1][1], "ratio": meds[1][0] / meds[0][0],
                                                       "ci95": [lo, hi], "distinguishable": lo > 1.0}

    # Side checks: separate named runs, never mixed into the main tables.
    side = {}
    side_stamps = set()
    for e, suffix, phase, n, only in [("es", "-warmup10", "warm", 30, None), ("oo", "-warmup10", "warm", 30, None),
                                      ("oo", "-early", "warm", 30, None), ("oo", "-early", "cold", 10, None),
                                      ("loki", "-q2scoped", "warm", 30, ["q2_fulltext"])]:
        if os.path.exists(os.path.join(RAW, f"{e}-{phase}{suffix}.csv")):
            side[f"{e}-{phase}{suffix}"] = load_phase(e, phase, sha, side_stamps, n, suffix, only)
    fresh = {}
    for e, _ in ENGINES:
        path = os.path.join(RAW, f"{e}-fresh-ids-B.csv")
        if os.path.exists(path):
            rows = [r for r in csv.DictReader(open(path)) if r["phase"] == "fresh"]
            if any(int(r["hits"]) < 1 for r in rows) or len(rows) != 30:
                problems.append(f"{e}-fresh-ids-B: incomplete or zero-hit rows")
                continue
            ms = [float(r["ms"]) for r in rows]
            fresh[e] = {"n": len(ms), "p50": pct(ms, 0.5), "p95": pct(ms, 0.95), "max": max(ms)}
    if problems:
        print("REFUSING TO REPORT (side checks):\n  " + "\n  ".join(problems[:40]))
        sys.exit(1)
    summary["side_checks"] = side
    summary["side_check_code_stamps"] = sorted(s for s in side_stamps if s)
    summary["fresh_request_ids"] = fresh

    def strip(o):
        if isinstance(o, dict):
            return {k: strip(v) for k, v in o.items() if k != "_ms"}
        if isinstance(o, float):
            return round(o, 3)
        return o
    json.dump(strip(summary), open(os.path.join(OUT, "summary.json"), "w"), indent=2)

    L = []
    d = summary["dataset"]
    E = summary["engines"]
    L.append(f"# Results\n\nDataset: {d['lines']:,} lines, {d['raw_bytes'] / 1e9:.2f} GB raw NDJSON, seed {d['seed']}, "
             f"sha256 `{d['dataset_sha256'][:16]}…`, code stamp `{summary['code_stamp']}`.\n")
    L.append("## Ingest, disk and resources\n")
    L.append("| | " + " | ".join(n for _, n in ENGINES) + " |")
    L.append("|---|" + "---|" * len(ENGINES))
    rows = [
        ("Ingest time (s)", lambda s: f"{s['ingest']['seconds']:,.0f}"),
        ("Lines/s", lambda s: f"{s['ingest']['lines_per_sec']:,.0f}"),
        ("Raw MB/s", lambda s: f"{s['ingest']['raw_mb_per_sec']:.1f}"),
        ("Request latency p50 / p95 / max (ms)", lambda s: f"{s['ingest']['batch_ms_p50']:,.0f} / {s['ingest']['batch_ms_p95']:,.0f} / {s['ingest']['batch_ms_max']:,.0f}"),
        ("Disk when the settle loop ended, apparent size (GB)", lambda s: f"{s['disk']['settle_bytes'] / 1e9:.2f}"),
        ("Disk, final, allocated (GB)", lambda s: f"{s['disk']['bytes'] / 1e9:.2f}"),
        ("Raw / final disk", lambda s: f"{s['disk']['raw_to_disk_ratio']:.1f}x"),
        ("Engine CPU during ingest, mean / p95 (cores of 4)", lambda s: f"{s['ingest']['cpu_cores_mean']:.2f} / {s['ingest']['cpu_cores_p95']:.2f}"),
        ("Anonymous memory during ingest, mean / peak (MiB)", lambda s: f"{s['ingest']['anon_mb_mean']:,.0f} / {s['ingest']['anon_mb_peak']:,.0f}"),
        ("Page cache charged to the engine, peak during ingest (MiB)", lambda s: f"{s['ingest']['file_mb_peak']:,.0f}"),
        ("CPU idle, final (cores)", lambda s: f"{s['idle']['cpu_cores_mean']:.3f}"),
        ("Anonymous memory idle, final, mean of 180 s (MiB)", lambda s: f"{s['idle']['anon_mb_mean']:,.0f}"),
        ("Load generator CPU without steal, mean / p95 (cores of 2)", lambda s: f"{s['ingest']['loadgen_cpu_cores_mean']:.2f} / {s['ingest']['loadgen_cpu_cores_p95']:.2f}"),
        ("Retries / failed docs", lambda s: f"{s['ingest']['retries']} / {s['ingest']['failed_docs']}"),
        ("Steal on the engine during ingest (%)", lambda s: f"{s['ingest']['steal_pct_mean']:.1f}"),
    ]
    for label, fn in rows:
        L.append(f"| {label} | " + " | ".join(fn(E[e]) for e, _ in ENGINES) + " |")
    L.append("\nFinal disk breakdown: " + "; ".join(
        f"{NAMES[e]} " + ", ".join(f"{k} {v / 1e9:.2f} GB" for k, v in sorted(E[e]['disk']['parts'].items()) if v > 5e6)
        + f" (measured {E[e]['disk']['final_at']})" for e, _ in ENGINES) + ".")
    for phase, n, hi_label in (("warm", 30, "p95"), ("cold", 10, "max")):
        title = (f"Warm queries (ms, p50 / p95, {n} runs each after 2 untimed passes)" if phase == "warm" else
                 f"Cold queries (ms, p50 / max, {n} runs each; stop, drop page cache, start, wait for ready, drop page cache before every run)")
        L.append(f"\n## {title}\n")
        L.append("| Query | " + " | ".join(n for _, n in ENGINES) + " | Fastest vs runner-up, rough 95% interval |")
        L.append("|---|" + "---|" * (len(ENGINES) + 1))
        for qid in QUERY_IDS:
            cells = []
            for e, _ in ENGINES:
                st = E[e]["queries"][qid][phase]
                cells.append(f"{st['p50']:,.1f} / {st[hi_label]:,.1f}")
            sep = summary["separation"][f"{phase}/{qid}"]
            mark = "" if sep["distinguishable"] else " (cannot tell)"
            L.append(f"| {qid} | " + " | ".join(cells) + f" | {NAMES[sep['fastest']]} {sep['ratio']:.2f}x [{sep['ci95'][0]:.2f}-{sep['ci95'][1]:.2f}]{mark} |")
    L.append("\n## Method checks\n")
    for e, n in ENGINES:
        dr = {qid: st["warm"]["drift_last10_over_first10"] for qid, st in E[e]["queries"].items()}
        worst = max(dr.items(), key=lambda kv: abs(kv[1] - 1))
        cv = max(((qid, st["warm"]["cv"]) for qid, st in E[e]["queries"].items()), key=lambda kv: kv[1])
        resets = E[e]["reset_ms_all_p50"]
        L.append(f"- {n}: worst warm drift (median of last 10 rounds / first 10) {worst[1]:.2f} on {worst[0]}; "
                 f"highest warm CV {cv[1]:.2f} on {cv[0]}; cold reset (stop, drop, start, ready, drop) median of all {len([1 for st in E[e]['queries'].values()]) * 10} resets {resets / 1000:.1f} s; idle anonymous memory first/last sample {E[e]['idle']['anon_mb_first_last'][0]:,.0f}/{E[e]['idle']['anon_mb_first_last'][1]:,.0f} MiB.")
    if side:
        L.append("\n## Side checks (separate runs, not in the tables above)\n")
        L.append("| Run | Query | p50 (ms) | p95 or max (ms) | Main run p50 (ms) |")
        L.append("|---|---|---|---|---|")
        for name, qs in side.items():
            e, phase = name.split("-")[0], name.split("-")[1]
            for qid in sorted(qs):
                st = qs[qid]
                hi = st["p95"] if phase == "warm" else st["max"]
                L.append(f"| {name} | {qid} | {st['p50']:,.1f} | {hi:,.1f} | {E[e]['queries'][qid][phase]['p50']:,.1f} |")
    if fresh:
        L.append("\n## Fresh request_id lookups (30 ids never queried before, after 30 other fresh ids as warm-up)\n")
        L.append("| Engine | p50 (ms) | p95 (ms) | max (ms) | Warm q7 p50, same id repeated (ms) |")
        L.append("|---|---|---|---|---|")
        for e, n in ENGINES:
            if e in fresh:
                f_ = fresh[e]
                L.append(f"| {n} | {f_['p50']:,.1f} | {f_['p95']:,.1f} | {f_['max']:,.1f} | {E[e]['queries']['q7_request_id']['warm']['p50']:,.1f} |")
    open(os.path.join(OUT, "summary.md"), "w").write("\n".join(L) + "\n")
    print("\n".join(L))


if __name__ == "__main__":
    main()
