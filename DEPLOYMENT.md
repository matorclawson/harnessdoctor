# Run Harnessdoctor across two hosts

ENG-UK runs the server. The machine hosting your sessions runs the collector. The original portable monitor and demo remain available through `./run` and `./run -demo`.

## Start ENG-UK

From the extracted server release, create the recovery key once. No person types or stores it elsewhere: it stays in this file, mode 0600, and is reused on later starts. The server refuses a file that is not 64 hexadecimal characters.

```sh
mkdir -p "$HOME/.config/harnessdoctor"
(umask 077; set -C; openssl rand -hex 32 > "$HOME/.config/harnessdoctor/owner.key")
./run server -owner-secret-file "$HOME/.config/harnessdoctor/owner.key" \
  -allowed-hosts eng-uk.example.ts.net
```

Replace the example DNS name with ENG-UK's full Tailscale name. In another terminal run `tailscale serve --bg http://127.0.0.1:8812` and open the HTTPS URL it prints. Use the exact authority (including a nondefault port) in `-allowed-hosts`. Keep the default loopback bind behind Serve. For direct HTTPS, supply `-listen IP:8812 -tls-cert server.pem -tls-key server.key` and connect using a name covered by the certificate and trusted by the collector. All non-loopback listeners require TLS, including listeners on tailnet IPs. Restrict access using the tailnet's access controls.

The server uses its local data directory for the journal, projection, collector public keys, approval state and delivery cursors. Configure GitHub CLI read access on this host and optionally configure alertURL and peers in the server inventory. The split server never probes tmux, usage logs or local Git checkouts. Use a separate data directory if also running the portable monitor.

## Sign in and pair

Signing in and pairing are one double handshake. There is no password.

1. Copy the collector executable for the host running your sessions. Give it execute permission and run `./harnessdoctor-0.4.3-collector-darwin-arm64 install --collector` on Apple silicon. The full release also supports `./install --collector`. Use the installed command printed by the installer or add its directory to PATH. Linux ARM64 and AMD64 are also supported.
2. Run `harnessdoctor login https://eng-uk.example.ts.net`. It shows code A and waits.
3. Open `https://eng-uk.example.ts.net/login` in your browser and enter code A. The page shows code B.
4. Paste code B into the waiting terminal, then select **Continue** in the browser. The browser now has an owner session and the CLI has a device credential. The profile holds the server URL, device ID and a locally generated private key. On macOS the standalone collector uses the user Application Support directory, on Linux the XDG config directory. HARNESSDOCTOR_CONFIG_DIR overrides both.
5. Run `harnessdoctor collector` under the same account and tmux server as your sessions. In a session's pane, run `harnessdoctor register --harness none`, replacing `none` with the name of whatever runs it. An explicit pane and stable ID can also be supplied. Generated IDs include a collector or host namespace. Re-registering an existing pane preserves its ID. An explicit ID conflict appears on the attention page and other observations in its batch continue. A replacement device may take over an ID after the original device is revoked. The collector rereads the local inventory. Open **Sessions** on the server to see the observation. Use matching `--config` arguments when supplying a custom inventory.

### Who may complete a handshake

- **First use.** While the server has no owner, the first completed handshake claims it. Keep the server reachable from your tailnet only, and complete the first handshake as soon as it starts. The server logs `ownership claimed`, and `/api/health` reports `owned`. Before sign-in that route answers HTTP 401 with only the `owned` value. A server with collectors paired by an earlier release already has an owner.
- **From a paired CLI.** Run `harnessdoctor login https://SERVER` again on a paired host to sign in another browser. The device keeps its identity.
- **From a signed-in browser.** To pair a new host, run `login` there and enter its code A in a browser that is already signed in. Enter only a code from a terminal where you started the sign-in yourself.
- **Recovery.** With no paired CLI and no signed-in browser, run this on the server host and follow the same two codes. The key is read from the file and never sent or typed:

  ```sh
  ./run login --recovery-key-file "$HOME/.config/harnessdoctor/owner.key" http://127.0.0.1:8812
  ```

  Open the server's usual HTTPS address in your browser for code A. Recovery signs in a browser and pairs no device.

A request expires after ten minutes. Each code works once. Five wrong web codes cancel that request. After eight wrong CLI codes in a minute, further wrong ones receive HTTP 429, while a correct code is still accepted. Requests are held in memory, so a restart cancels them.

**What a paired device can do.** Its credential can start an owner sign-in, so every account or process able to read the profile can become the owner. [Run the collector under its own account](#run-the-collector-under-its-own-account-macos). Revoke a device from **Collectors**: its signed requests are rejected, and **Sign out everywhere** ends sessions it already opened. The local collector continues buffering within its retention budget. Preserve a revoked profile and its outbox when investigating a device. Enroll a replacement under a separate config directory.

## Run the collector under its own account (macOS)

A paired collector profile can start an owner sign-in. If the programs you monitor can read it, they can become the owner. Run the collector as its own user, here `harnessdoctor`, and your sessions as another, here the session account. The CLI keeps the profile directory at 0700 and refuses a profile other accounts can read.

An administrator performs these steps. The tmux sharing in step 3 has not yet been verified on a real host.

1. Create the `harnessdoctor` user with a home directory. The session account must not be able to run commands as that user or as root without a password.
2. Install the collector as that user: `sudo -H -u harnessdoctor ./harnessdoctor-0.4.3-collector-darwin-arm64 install --collector`.
3. Let that user reach the session account's tmux server. As the session account, run `tmux server-access -a harnessdoctor` (tmux 3.3 or later; add `-L NAME` for a named server). The user also needs search permission on the socket's directory and read and write permission on the socket. Reapply both after a restart clears `/private/tmp`. Access to the socket also allows typing into sessions, which the collector never does.
4. Create an inventory the session account writes and the collector reads:

   ```sh
   sudo install -d -o SESSION_ACCOUNT -m 0755 /Users/Shared/harnessdoctor
   ```

   As the session account, register each session with `--config /Users/Shared/harnessdoctor/sessions.json`. Make the file readable once with `chmod 0644`; registration keeps its permissions.
5. Sign in and pair with `sudo -H -u harnessdoctor /Users/harnessdoctor/.local/bin/harnessdoctor login https://SERVER`. Keep `-H`: without it the profile is written under the caller's home.
6. Start the collector from a LaunchDaemon with `UserName` set to `harnessdoctor`, `HARNESSDOCTOR_CONFIG_DIR` set to a directory in that user's home that holds the profile, and a `PATH` containing tmux:

   ```sh
   harnessdoctor collector --config /Users/Shared/harnessdoctor/sessions.json --tmux-socket /private/tmp/tmux-UID/NAME
   ```

7. Revoke any device paired from the session account, then delete its profile. Deleting the file alone does not revoke copies.

Limits under a separate account: usage logs private to the session account stay unread, so token usage is blank. Git refuses repositories owned by another user, so repository views are empty. **Do not add `safe.directory` exceptions for this user:** a monitored repository's Git configuration could then run commands as the collector and read its profile.

## Delivery and operations

The collector samples every six seconds by default. Set `--interval` to change this. It shares a tmux inventory, batched captures and process census across sessions. Repository scans run approximately once per minute. Capture text, local paths, changed filenames and process arguments stay on the collector. Wire observations contain classification identifiers, fingerprints, counters, timestamps and Git identifiers. Usage file identity and byte offsets stay in the collector's durable delivery checkpoints.

The client appends observations to a local Dostoevsky journal before sending a signed batch. Defaults are 64 observations per request, 256 MiB of retained record frames and seven days. Set `--batch`, `--outbox-bytes` and `--outbox-age` on the collector. The byte budget excludes store metadata and temporary space for rewriting retained frames. Retention drops the oldest records and reports the discarded range and count. The server counts only offsets it actually missed. Pending and disconnected devices use the same queue. Idle clients contact the server about every ten seconds. A missing heartbeat for 60 seconds produces one item per collector on the attention page.

The server defaults to 30 days and a 1 GiB journal budget. Configure `-journal-age` and `-journal-bytes` on the server. It checks periodically, preserves the latest projection and sketch anchors, and retains alert delivery state. Give the journal spare disk space for a compaction rewrite. If the projection checkpoint is missing or rejected after compaction, the server rebuilds from the first retained record. `/api/health` and the attention page then report the offset where recovery started, and keep reporting it across restarts: history before that offset is missing. A watch cursor older than retention receives HTTP 410. Refresh the sessions snapshot and watch from its cursor. Keep the server data directory together during backup and restore. Owner access provides sign-out for this browser or all browsers. Sign in again after restarting the server. The CLI status command sends no credential and directs you to sign in on authenticated deployments.

## Build and verify

Run `make verify` with Go 1.22+, Node 24 and npm. The gate checks formatting, vet, race tests and the daemon build, audits the lock against web/lock-audit.tsv, then performs a clean UI installation with lifecycle scripts disabled and builds the static UI. A build host using an offline cache needs tarballs for its OS and architecture. Build a tagged release with `./scripts/package-release.sh` after verification. It emits both the portable release and individual collectors. The supplied base uses the organization's own build host.
