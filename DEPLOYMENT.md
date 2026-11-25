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

Replace the example DNS name with ENG-UK's full Tailscale name, and use the exact authority (including a nondefault port) in `-allowed-hosts`. Keep the default loopback bind. **Do not open a route to the server yet:** complete [the first claim](#first-claim) on the server host, then run `tailscale serve --bg http://127.0.0.1:8812`. For direct HTTPS, claim on the loopback listener first, then restart with `-listen IP:8812 -tls-cert server.pem -tls-key server.key` and connect using a name covered by the certificate and trusted by the collector. All non-loopback listeners require TLS, including listeners on tailnet IPs. Restrict access using the tailnet's access controls.

The server uses its local data directory for the journal, projection, collector public keys, approval state and delivery cursors. Configure GitHub CLI read access on this host and optionally configure alertURL and peers in the server inventory. The split server never probes tmux, usage logs or local Git checkouts. Use a separate data directory if also running the portable monitor.

## Credentials

Sign-in and pairing are a double handshake: the CLI shows code A, a browser takes it and shows code B, and the CLI takes B. There is no password. A request expires after ten minutes and each code works once. Five wrong web codes cancel a request. After eight wrong CLI codes in a minute, further wrong ones receive HTTP 429, while a correct code is still accepted. Requests are held in memory, so a restart cancels them.

| Credential | Created by | Can do | Cannot do |
|---|---|---|---|
| Collector | `collector pair`, approved in a signed-in browser | Send observations | Sign anyone in |
| Owner CLI | `login`, approved in a signed-in browser | Sign in browsers | Send observations |
| Recovery key file | The server's administrator | Claim a new server and sign in a browser | Pair a device |

Collectors paired by an earlier release keep sending observations and cannot sign anyone in. The page beside code B says what the request grants: a collector, an owner CLI or a sign-in of that browser. For an owner CLI it first asks you to allow it, and shows no code until you do. Approving a device never signs a browser in. The device is paired when the approving browser selects **Continue** while its owner session is still active; if that session ended, nothing is paired.

Anyone who can reach the server can start anonymous requests, and a flood can push an unapproved one out. To prevent that, select **Add a device** on **Collectors** first and pass the code it shows as `--slot CODE` to `collector pair` or `login`. A slot works once, lasts ten minutes and ends if you sign out. It reserves a place only: you still enter code A.

Revoking a device on **Collectors** rejects its next request and signs out the browsers it signed in. Devices it did not itself sign in are unaffected, so review the list after revoking an owner CLI. Anything able to read an owner CLI profile (`owner.json`) can become the owner. Anything able to read a collector profile (`collector.json`) can send false observations.

## First claim

A new server, or one upgraded from an earlier release, has no owner. Only a request signed with the recovery key file can claim it. Claim it on the server host before opening any route.

1. As the server's user, in the release directory:

   ```sh
   ./run login --recovery-key-file "$HOME/.config/harnessdoctor/owner.key" http://127.0.0.1:8812
   ```

   The key is read from the file and never sent, shown or typed. The command shows code A and waits.
2. Complete the browser half at `http://127.0.0.1:8812/login`: enter code A, paste code B into the waiting terminal, then select **Continue**. On a host without a browser, use a second terminal:

   ```sh
   jar=$(mktemp); base=http://127.0.0.1:8812
   csrf=$(curl -s -c "$jar" -b "$jar" $base/login | sed -n 's/.*name="csrf" value="\([^"]*\)".*/\1/p')
   curl -s -c "$jar" -b "$jar" --data-urlencode "csrf=$csrf" --data-urlencode "code=CODE_A" -o /dev/null -w '%{http_code}\n' $base/login   # 303
   curl -s -c "$jar" -b "$jar" $base/login/confirm | sed -n 's/.*<strong><code>\([^<]*\)<.*/\1/p'   # code B: paste into the first terminal
   curl -s -c "$jar" -b "$jar" -o /dev/null -w '%{http_code}\n' $base/login/confirm   # 303 after the terminal confirms
   rm "$jar"
   ```

3. The server logs `ownership claimed`, and `/api/health` reports `owned`. Before sign-in that route answers HTTP 401 with only the `owned` value. Now open the route.

## Signing in

The owner needs only a browser. To sign in without an owner CLI, the server's administrator runs the command in step 1 again and gives code A to the owner, who enters it at `https://SERVER/login` and gives code B back. The administrator pastes it into the waiting terminal and the owner selects **Continue**. Pass the codes directly between those two people. If the page says the code is already used, cancel the command and start again.

Owner sessions last eight hours and end at a server restart. To sign in again without the administrator, pair an owner CLI on your own computer with `harnessdoctor login https://SERVER` while you are signed in. Running the same command later signs in any browser.

## Single-user quick start

Use this only when you alone run programs under your account. Otherwise follow the shared-seat setup.

1. Copy the collector executable for the host running your sessions. Give it execute permission and run `./harnessdoctor-0.4.3-collector-darwin-arm64 install --collector` on Apple silicon. The full release also supports `./install --collector`. Use the installed command printed by the installer or add its directory to PATH. Linux ARM64 and AMD64 are also supported.
2. Run `harnessdoctor collector pair https://eng-uk.example.ts.net`. Enter its code at `/login` in a signed-in browser, paste the page's code back, then select **Continue**. The profile holds the server URL, device ID and a locally generated private key. On macOS the standalone collector uses the user Application Support directory, on Linux the XDG config directory. HARNESSDOCTOR_CONFIG_DIR overrides both.
3. Run `harnessdoctor collector` under the same account and tmux server as your sessions. In a session's pane, run `harnessdoctor register --harness none`, replacing `none` with the name of whatever runs it. An explicit pane and stable ID can also be supplied. Generated IDs include a collector or host namespace. Re-registering an existing pane preserves its ID. An explicit ID conflict appears on the attention page and other observations in its batch continue. A replacement device may take over an ID after the original device is revoked. The collector rereads the local inventory. Use matching `--config` arguments when supplying a custom inventory.

A revoked collector keeps buffering within its retention budget. Preserve its profile and outbox when investigating, and enroll a replacement under a separate config directory.

## Shared-seat setup (macOS)

Use this when agents or other people share the account running the sessions. Set the account and inventory boundary **before pairing anything**. Here the collector runs as `harnessdoctor` and sessions run as the session account. Pair no owner CLI under either account.

An administrator performs these steps. The tmux sharing in step 3 has not yet been verified on a real host.

1. Create the `harnessdoctor` user with a home directory. The session account must not be able to run commands as that user or as root without a password.
2. Install the collector as that user: `sudo -H -u harnessdoctor ./harnessdoctor-0.4.3-collector-darwin-arm64 install --collector`.
3. Share the session account's tmux server **read-only**. As the session account, with `-L NAME` for a named server:

   ```sh
   tmux -L NAME server-access -a -r harnessdoctor
   tmux -L NAME server-access -l
   ```

   The list must show `harnessdoctor` as read-only (`R`). Never grant `-w`. The user also needs filesystem permission to search the socket's directory and to open the socket; those only allow connecting, and tmux still enforces read-only. Reapply after a restart clears `/private/tmp`. Then prove that the user can run what the collector runs: `list-panes -a`, `display-message -p` and `capture-pane -p`. If tmux refuses any of them to a read-only client, stop. Do not grant write access.
4. Create an inventory the session account writes and the collector reads:

   ```sh
   sudo install -d -o SESSION_ACCOUNT -m 0755 /Users/Shared/harnessdoctor
   ```

   As the session account, register each session with `--config /Users/Shared/harnessdoctor/sessions.json`. Make the file readable once with `chmod 0644`; registration keeps its permissions.
5. Now pair: `sudo -H -u harnessdoctor /Users/harnessdoctor/.local/bin/harnessdoctor collector pair https://SERVER`, approved in a signed-in browser. Keep `-H`: without it the profile is written under the caller's home. The CLI keeps the profile directory at 0700 and refuses a profile other accounts can read.
6. Start the collector from a LaunchDaemon with `UserName` set to `harnessdoctor`, `HARNESSDOCTOR_CONFIG_DIR` set to the directory in that user's home that holds the profile, and a `PATH` containing tmux:

   ```sh
   harnessdoctor collector --config /Users/Shared/harnessdoctor/sessions.json --tmux-socket /private/tmp/tmux-UID/NAME
   ```

7. Revoke any device previously paired from the session account, then delete its profile. Deleting the file alone does not revoke copies.

Limits under a separate account: usage logs private to the session account stay unread, so token usage is blank. Git refuses repositories owned by another user, so repository views are empty. **Do not add `safe.directory` exceptions for this user:** a monitored repository's Git configuration could then run commands as the collector and read its profile.

## Delivery and operations

The collector samples every six seconds by default. Set `--interval` to change this. It shares a tmux inventory, batched captures and process census across sessions. Repository scans run approximately once per minute. Capture text, local paths, changed filenames and process arguments stay on the collector. Wire observations contain classification identifiers, fingerprints, counters, timestamps and Git identifiers. Usage file identity and byte offsets stay in the collector's durable delivery checkpoints.

The client appends observations to a local Dostoevsky journal before sending a signed batch. Defaults are 64 observations per request, 256 MiB of retained record frames and seven days. Set `--batch`, `--outbox-bytes` and `--outbox-age` on the collector. The byte budget excludes store metadata and temporary space for rewriting retained frames. Retention drops the oldest records and reports the discarded range and count. The server counts only offsets it actually missed. Pending and disconnected devices use the same queue. Idle clients contact the server about every ten seconds. A missing heartbeat for 60 seconds produces one item per collector on the attention page.

The server defaults to 30 days and a 1 GiB journal budget. Configure `-journal-age` and `-journal-bytes` on the server. It checks periodically, preserves the latest projection and sketch anchors, and retains alert delivery state. Give the journal spare disk space for a compaction rewrite. If the projection checkpoint is missing or rejected after compaction, the server rebuilds from the first retained record. `/api/health` and the attention page then report the offset where recovery started, and keep reporting it across restarts: history before that offset is missing. A watch cursor older than retention receives HTTP 410. Refresh the sessions snapshot and watch from its cursor. Keep the server data directory together during backup and restore. Owner access provides sign-out for this browser or all browsers. Sign in again after restarting the server. The CLI status command sends no credential and directs you to sign in on authenticated deployments.

## Build and verify

Run `make verify` with Go 1.22+, Node 24 and npm. The gate checks formatting, vet, race tests and the daemon build, audits the lock against web/lock-audit.tsv, then performs a clean UI installation with lifecycle scripts disabled and builds the static UI. A build host using an offline cache needs tarballs for its OS and architecture. Build a tagged release with `./scripts/package-release.sh` after verification. It emits both the portable release and individual collectors. The supplied base uses the organization's own build host.
