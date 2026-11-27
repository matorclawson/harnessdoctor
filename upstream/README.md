# Independent Dostoevsky proposals

The six patch files apply independently to commit 6f35c74b. Clone github.com/rodriveracom/dostoevsky, create a branch at that revision and run git apply with the desired patch. Each patch contains its own merge, round-trip checkpoint test and update benchmark. Open separate upstream PRs after maintainer review. None has been published. JSON checkpointing uses the Go standard library.

| Patch | Working storage and accuracy |
|---|---|
| frequency | 32 KiB counters, four rows of width 1,024. Estimates may overcount collisions. The seeded accuracy test measures error after merging. Saturates at uint64 maximum. |
| membership | 2 KiB, seven probes. No false negatives for inserted hashes. False-positive probability depends on fill and input hash quality. Tests include 10,000 absent queries. |
| signature | 512 bytes of signed votes yielding a 64-bit SimHash. Hamming distance estimates feature similarity. Exact bit voting under merge within int64 range. |
| durationbins | 32 KiB counters plus two totals. Nearest-rank upper bound has under 1/64 relative bucket width, with exact small integer and zero values. |
| heavy | 32 entries of three uint64s, plus slice storage. Entry error is tracked explicitly. Merge uses temporary space for up to 64 candidates. |
| decay | Timestamp, weight and half-life. Three counters give 1-, 5- and 60-minute exponential half-lives. The result is a weighted count with floating-point rounding. |

See receipts/sketches.txt for local update measurements. Long-run saturation, adversarial accuracy, core throughput and memory regression on the upstream reference host require maintainer acceptance.
