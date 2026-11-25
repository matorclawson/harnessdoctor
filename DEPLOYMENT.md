# Run Harnessdoctor across two hosts

ENG-UK runs the server. The machine running Codex or Claude Code runs the collector. The original portable monitor and demo remain available through `./run` and `./run -demo`.

## Start ENG-UK

From the extracted server release, create an owner access key once. Store the key in your password manager for signing in. Reuse the same file on subsequent starts.

```sh
mkdir -p "$HOME/.config/harnessdoctor"
(umask 077; set -C; openssl rand -hex 32 > "$HOME/.config/harnessdoctor/owner.key")
./run server -owner-secret-file "$HOME/.config/harnessdoctor/owner.key" \
  -allowed-hosts eng-uk.example.ts.net
```

Replace the example DNS name with ENG-UK's full Tailscale name. In another terminal run `tailscale serve --bg http://127.0.0.1:8812` and open the HTTPS URL it prints. Use the exact authority (including a nondefault port) in `-allowed-hosts`. Keep the default loopback bind behind Serve. For direct HTTPS, supply `-listen IP:8812 -tls-cert server.pem -tls-key server.key` and connect using a name covered by the certificate and trusted by the collector. All non-loopback listeners require TLS, including listeners on tailnet IPs. Restrict access using the tailnet's access controls.

The server uses its local data directory for the journal, projection, collector public keys, approval state and delivery cursors. Configure GitHub CLI read access on this host and optionally configure alertURL and peers in the server inventory. The split server never probes tmux, usage logs or local Git checkouts. Use a separate data directory if also running the portable monitor.

## Pair the host running your sessions

1. Sign in to ENG-UK, open **Collectors**, and select **Generate pairing token**. Generating a token replaces any outstanding token. It expires in ten minutes.
2. Copy the collector executable for that host. Give it execute permission and run `./harnessdoctor-0.4.1-collector-darwin-arm64 install --collector` on Apple silicon. The full release also supports `./install --collector`. Use the installed command printed by the installer or add its directory to PATH. Linux ARM64 and AMD64 are also supported.
3. Run `harnessdoctor collector pair https://eng-uk.example.ts.net` locally and paste the token at the hidden prompt. The profile contains the server URL, device ID and locally generated private key. Keep it private. On macOS the standalone collector uses the user Application Support directory, on Linux the XDG config directory. HARNESSDOCTOR_CONFIG_DIR overrides both.
4. Compare the **device ID and confirmation code** on the host with the pending device on **Collectors**. Refresh the page to see a newly paired device. Choose **Approve matching code**. The collector may be started before approval. Approval expires at the original ten-minute token deadline. For an expired enrollment, issue a fresh token and run the same pairing command again to retain the key, device ID and queued data.
5. Run `harnessdoctor collector` under the same account and tmux server as the coding tools. In a harness pane, run `harnessdoctor register --harness codex` or `harnessdoctor register --harness claude-code`. An explicit pane and stable ID can also be supplied. Generated IDs include a collector or host namespace. Re-registering an existing pane preserves its ID. An explicit ID conflict appears on the attention page and other observations in its batch continue. A replacement device may take over an ID after the original device is revoked. The collector rereads the local inventory. Open **Sessions** on ENG-UK to see the observation. Use matching `--config` arguments when supplying a custom inventory.
6. Revoke a device from **Collectors** to reject its next signed request. The local collector continues buffering within its retention budget. Preserve a revoked profile and its outbox when investigating a device. Enroll a replacement under a separate config directory.

## Delivery and operations

The collector samples every six seconds by default. Set `--interval` to change this. It shares a tmux inventory, batched captures and process census across sessions. Repository scans run approximately once per minute. Capture text, local paths, changed filenames and process arguments stay on the collector. Wire observations contain classification identifiers, fingerprints, counters, timestamps and Git identifiers. Usage file identity and byte offsets stay in the collector's durable delivery checkpoints.

The client appends observations to a local Dostoevsky journal before sending a signed batch. Defaults are 64 observations per request, 256 MiB of retained record frames and seven days. Set `--batch`, `--outbox-bytes` and `--outbox-age` on the collector. The byte budget excludes store metadata and temporary space for rewriting retained frames. Retention drops the oldest records and reports the discarded range and count. The server counts only offsets it actually missed. Pending and disconnected devices use the same queue. Idle clients contact the server about every ten seconds. A missing heartbeat for 60 seconds produces one item per collector on the attention page.

The server defaults to 30 days and a 1 GiB journal budget. Configure `-journal-age` and `-journal-bytes` on the server. It checks periodically, preserves the latest projection and sketch anchors, and retains alert delivery state. Give the journal spare disk space for a compaction rewrite. If the projection checkpoint is missing or rejected after compaction, the server rebuilds from the first retained record. `/api/health` and the attention page then report the offset where recovery started, and keep reporting it across restarts: history before that offset is missing. A watch cursor older than retention receives HTTP 410. Refresh the sessions snapshot and watch from its cursor. Keep the server data directory together during backup and restore. Owner access provides sign-out for this browser or all browsers. After eight wrong owner keys in a minute, further wrong keys receive HTTP 429 until the window clears. The correct key is accepted at any time, so other callers cannot lock the owner out. The throttle therefore does not limit how fast a key can be guessed: generate the owner key randomly, as shown above. Sign in again after restarting the server. The CLI status command uses the owner API and directs the operator to sign in on authenticated deployments.

## Build and verify

Run `make verify` with Go 1.22+, Node 24 and npm. The gate checks formatting, vet, race tests and the daemon build, audits the lock against web/lock-audit.tsv, then performs a clean UI installation with lifecycle scripts disabled and builds the static UI. A build host using an offline cache needs tarballs for its OS and architecture. Build a tagged release with `./scripts/package-release.sh` after verification. It emits both the portable release and individual collectors. The supplied base uses the organization's own build host.
