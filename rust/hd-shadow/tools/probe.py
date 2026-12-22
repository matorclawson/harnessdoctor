#!/usr/bin/env python3
"""Times N runs of a local command and prints p50, p99 and max in microseconds.

    probe.py LABEL N COMMAND [ARG...]

Used for go_p99_us_before_vs_during: 100 runs of the collector's local status
call while hd-shadow runs ("during") and again once it has stopped ("without").
Each run's output is discarded; a run that exits nonzero is counted. Read-only.
"""
import json
import subprocess
import sys
import time


def main(label, n, cmd):
    us, failed = [], 0
    for _ in range(n):
        t = time.perf_counter_ns()
        r = subprocess.run(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        us.append((time.perf_counter_ns() - t) // 1000)
        failed += r.returncode != 0
        time.sleep(0.05)
    us.sort()
    pick = lambda p: us[round((len(us) - 1) * p)]
    print(json.dumps({
        "schema": "hd.shadow.probe.v1",
        "label": label,
        "at": int(time.time()),
        "command": cmd,
        "n": n,
        "failed": failed,
        "p50_us": pick(0.5),
        "p99_us": pick(0.99),
        "max_us": us[-1],
    }))


if __name__ == "__main__":
    if len(sys.argv) < 4:
        sys.exit(__doc__)
    main(sys.argv[1], int(sys.argv[2]), sys.argv[4 - 1:])
