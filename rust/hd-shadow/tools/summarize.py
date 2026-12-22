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


def main(state):
    start = json.load(open(f"{state}/start.json"))
    rows = [json.loads(l) for l in open(f"{state}/metrics.ndjson") if l.strip()]
    if not rows:
        sys.exit("no receipts yet")
    last = rows[-1]
    times = [r["at"] for r in rows]
    gaps = [b - a for a, b in zip(times, times[1:])]
    p99 = [r["append_us"]["p99"] for r in rows]
    out = {
        "schema": "hd.shadow.receipt24.v1",
        "started_iso": start["started_iso"],
        "last_iso": last["at_iso"],
        "duration_s": last["at"] - start["started"],
        "binary_sha256": start["binary_sha256"],
        "offered_batches": last["offered_batches"],
        "persisted_batches": last["persisted_batches"],
        "queue_drops": last["queue_drops"],
        "go_p99_us_before_vs_during": last["go_p99_us_before_vs_during"],
        "reopen_parity_errors": last["reopen_parity_errors"],
        "disk_quota_high_water_bytes": last["disk_quota_high_water_bytes"],
        "drop_rate": round(last["queue_drops"] / max(1, last["offered_batches"]), 5),
        "drop_reasons": last.get("drop_reasons", {}),
        "oversize_frames": last.get("oversize_frames", 0),
        "parity_checks": last["parity_checks"],
        "parity_verified_batches": last["parity_verified_batches"],
        "bad_frames": last["bad_frames"],
        "journal_rewrites": last["rewrites"],
        "rss_kib_max": max(r["rss_kib_max"] for r in rows),
        "append_us_p99_median": statistics.median(p99),
        "append_us_p99_max": max(p99),
        "queue_lag_bytes_max": max(r["queue_lag_bytes"] for r in rows),
        "samples": len(rows),
        "longest_gap_between_samples_s": max(gaps) if gaps else 0,
    }
    print(json.dumps(out, indent=1))


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    main(sys.argv[1])
