#!/usr/bin/env python3
"""The 24-hour receipt of an hd-shadow run, from its state directory.

    summarize.py STATE_DIR

Reads start.json and metrics.ndjson (one receipt per minute) and prints one JSON
object: the council's tuple taken from the last receipt, and how the run went
over time (duration, samples, RSS, append latency, drop rate, gaps in the
samples). Read-only. The go_p99 pair stays null until a collector latency source
is defined; it is not made up.
"""
import json
import statistics
import sys
import time


def probe(state, name):
    try:
        p = json.load(open(f"{state}/probe-{name}.json"))
    except (OSError, ValueError):
        return None
    return {k: p[k] for k in ("n", "failed", "p50_us", "p99_us", "max_us", "at")}


SUMS = ("offered_batches", "persisted_batches", "queue_drops", "oversize_frames",
        "reopen_parity_errors", "parity_checks", "parity_verified_batches",
        "bad_frames", "rewrites", "offered_records")
MAXES = ("disk_quota_high_water_bytes", "rss_kib_max", "queue_lag_bytes")


def main(state):
    start = json.load(open(f"{state}/start.json"))
    rows = [json.loads(l) for l in open(f"{state}/metrics.ndjson") if l.strip()]
    if not rows:
        sys.exit("no receipts yet")
    # A restart starts the counters again: one run per start time, each ending at
    # its last receipt, and the totals are their sum.
    runs = {}
    for r in rows:
        runs[r["started"]] = r
    last = max(runs.values(), key=lambda r: r["at"])
    first = min(runs)
    times = [r["at"] for r in rows]
    gaps = [b - a for a, b in zip(times, times[1:])]
    p99 = [r["append_us"]["p99"] for r in rows]
    total = {k: sum(r.get(k, 0) for r in runs.values()) for k in SUMS}
    peak = {k: max(r.get(k, 0) for r in rows) for k in MAXES}
    reasons = {}
    for r in runs.values():
        for k, v in r.get("drop_reasons", {}).items():
            reasons[k] = reasons.get(k, 0) + v
    out = {
        "schema": "hd.shadow.receipt24.v1",
        "started_iso": iso(first),
        "last_iso": last["at_iso"],
        "duration_s": last["at"] - first,
        "runs": [
            {
                "started_iso": iso(k),
                "last_iso": r["at_iso"],
                "offered_batches": r["offered_batches"],
                "persisted_batches": r["persisted_batches"],
                "queue_drops": r["queue_drops"],
                "reopen_parity_errors": r["reopen_parity_errors"],
            }
            for k, r in sorted(runs.items())
        ],
        "binary_sha256_of_last_run": start["binary_sha256"],
        "offered_batches": total["offered_batches"],
        "persisted_batches": total["persisted_batches"],
        "queue_drops": total["queue_drops"],
        # 100 runs of the collector host's local status call (`harnessdoctor discover`,
        # the collector has no listener of its own), while hd-shadow runs and once it
        # has stopped. Null where a probe was not run.
        "go_p99_us_before_vs_during": {
            "without": probe(state, "without"),
            "during": probe(state, "during"),
            "call": "harnessdoctor discover",
        },
        "reopen_parity_errors": total["reopen_parity_errors"],
        "disk_quota_high_water_bytes": peak["disk_quota_high_water_bytes"],
        "drop_rate": round(total["queue_drops"] / max(1, total["offered_batches"]), 5),
        "drop_reasons": reasons,
        "oversize_frames": total["oversize_frames"],
        "parity_checks": total["parity_checks"],
        "parity_verified_batches": total["parity_verified_batches"],
        "bad_frames": total["bad_frames"],
        "journal_rewrites": total["rewrites"],
        "rss_kib_max": peak["rss_kib_max"],
        "append_us_p99_median": statistics.median(p99),
        "append_us_p99_max": max(p99),
        "queue_lag_bytes_max": peak["queue_lag_bytes"],
        "samples": len(rows),
        "longest_gap_between_samples_s": max(gaps) if gaps else 0,
    }
    print(json.dumps(out, indent=1))


def iso(t):
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(t))


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    main(sys.argv[1])
