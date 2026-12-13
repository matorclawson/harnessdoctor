# Proposed OAI roster vectors

`vectors-5fe24ab.jsonl.gz` is the output of `contracts/roster-v1/vectors.py` at OpenAgentInbox commit `5fe24ab`, compressed with gzip mtime 0. The uncompressed JSONL SHA-256 is `2f59f7343b64a0396f96c82491b9a314a181c812d1285075d095e4fb3ec9033c`. Regenerate from that pinned source and compare its hash before updating. These are draft interoperability cases, not a frozen contract or evidence of a deployed producer. The test exercises structural acceptance and the proposed 15-minute/two-minute freshness thresholds; it does not establish clock trust or delivery.

The imported-received-time vector tests structure only: the wire data does not identify imported records or prove receipt time, and the test cannot validate UI labeling.
