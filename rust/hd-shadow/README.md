# hd-shadow

A read-only shadow tap for the Dostoevsky v42.28 pilot. It tails the Go collector's
`journal.v1`, mirrors each complete frame into a v42.28 stream in batches of 64 under
its own state directory, replays the stream after reopening it and compares each
batch with the digest taken when it was written, and writes `receipt.json` (the
council's tuple and more) once a minute. It opens the journal read-only and takes no
lock, has no network code, and writes only below `--state`.

The frames already seen are remembered only while it runs. A journal replaced while
it was stopped is read from its start, so frames mirrored before can be sent again.

Build (offline, inside the qualified workspace, source ZIP checked by SHA-256):

    rust/hd-shadow/build.sh PATH/Dostoevsky-v42.28-Source.zip WORKDIR

Run:

    hd-shadow --journal OUTBOX_DIR --state STATE_DIR --duration 86400

`touch STATE_DIR/STOP` ends it after a final flush and replay. It is not a member of
the `rust/` workspace; its dependencies are the locked set of the qualified source.
