# Run Harnessdoctor across two hosts

One machine runs the server. The machine hosting your sessions runs the collector. The original portable monitor and demo remain available through `./run` and `./run -demo`.

Every command below is labelled with the account, the machine and whether it uses sudo. The CLI refuses to run account commands as root.

## Start the server

From the extracted server release, create the recovery key once. No person types or stores it elsewhere: it stays in this file, mode 0600, and is reused on later starts. The server refuses a file that is not 64 hexadecimal characters.

**Run as:** the server's service user · **Where:** the server · **sudo:** no, do not use sudo

```sh
mkdir -p "$HOME/.config/harnessdoctor"
(umask 077; set -C; openssl rand -hex 32 > "$HOME/.config/harnessdoctor/owner.key")
./run server -owner-secret-file "$HOME/.config/harnessdoctor/owner.key" \
  -allowed-hosts server.example.ts.net
```

Replace the example DNS name with the server's full Tailscale name, and use the exact authority (including a nondefault port) in `-allowed-hosts`. Keep the default loopback bind. Open the route with the command below, then make [the first sign-in](#first-claim); until then the server has no owner and only someone who can use its recovery key file can make one. For direct HTTPS, restart with `-listen IP:8812 -tls-cert server.pem -tls-key server.key` and connect using a name covered by the certificate and trusted by the collector, and name it in `-allowed-hosts`.

**Run as:** an administrator, with sudo · **Where:** the server · **sudo:** yes

```sh
sudo tailscale serve --bg http://127.0.0.1:8812
```

 All non-loopback listeners require TLS, including listeners on tailnet IPs. Restrict access using the tailnet's access controls.

The server uses its local data directory for the journal, projection, collector public keys, approval state and delivery cursors. Configure GitHub CLI read access on this host and optionally configure alertURL and peers in the server inventory. The split server never probes tmux, usage logs or local Git checkouts. Use a separate data directory if also running the portable monitor.

## Credentials

The owner sets a username and password from a [setup link](#first-claim). Pairing, and signing in with a CLI, are a double handshake: the CLI shows code A, a browser takes it and shows code B, and the CLI takes B. See also [Signing in](#signing-in). A request expires after ten minutes and each code works once. Five wrong web codes cancel a request. After eight wrong CLI codes in a minute, further wrong ones receive HTTP 429, while a correct code is still accepted. Requests are held in memory, so a restart cancels them.

| Credential | Created by | Can do | Cannot do |
|---|---|---|---|
| Collector | `collector pair`, approved in a signed-in browser | Send observations | Sign anyone in |
| Owner CLI | `login`, approved in a signed-in browser | Sign in browsers | Send observations |
| Recovery key file | The server's administrator | Claim a new server and sign in a browser | Pair a device |
| Setup link | The server's administrator, with `harnessdoctor-upgrade setup` | Claim a new server, set or replace the password and sign everyone else out; once, within 15 minutes | Pair or revoke a device |
| Password | The setup link, or a signed-in owner under **Account** | Sign in a browser, with full owner access | Claim a new server |

Collectors paired by an earlier release keep sending observations and cannot sign anyone in. The page beside code B says what the request grants: a collector, an owner CLI or a sign-in of that browser. For an owner CLI it first asks you to allow it, and shows no code until you do. Approving a device never signs a browser in. The page finishes by itself, and the device is paired only while the approving owner session is still active; if that session ended, nothing is paired.

Anyone who can reach the server can start anonymous requests, and a flood can push an unapproved one out. To prevent that, select **Add a device** on **Devices** first and pass the code it shows as `--slot CODE` to `collector pair` or `login`. A slot works once, lasts ten minutes and ends if you sign out. It reserves a place only: you still enter code A.

Revoking a device on **Devices** rejects its next request and signs out the browsers it signed in. Devices it did not itself sign in are unaffected, so review the list after revoking an owner CLI. Anything able to read an owner CLI profile (`owner.json`) can become the owner. Anything able to read a collector profile (`collector.json`) can send false observations.

## First claim

A new server has no owner. The first sign-in needs a browser and the server's administrator: no CLI to install and no key to copy.

1. In your own terminal on the server, run the command that `/login` shows. For [a managed install](#install-the-server-so-it-can-be-upgraded) it is:

   **Run as:** an administrator · **Where:** the server · **sudo:** yes

   ```sh
   sudo harnessdoctor-upgrade setup
   ```

   On a managed install that has never been upgraded the command is not installed yet; `/login` then shows `sudo sh` with the release's own `upgrade.sh` and `setup`. For any other install, `/login` shows the full path of the running program and its data directory; run it as shown, as the account that runs the server. Anyone who can reach `/login` sees those paths.
2. Open the link it prints and choose a username and password. You are signed in.

The link works once, for 15 minutes; a newer one replaces it. Its code sits after the `#`, which browsers do not send in the request line, and the server stores only the code's hash. Whoever opens the link first can become the owner, so run the command yourself and do not paste the link anywhere. The command runs the release as the account that owns the data directory and never as root: a server whose data belongs to root must first be given its own account. Wrong codes against an outstanding link are limited apart from password attempts. It is shown only in a terminal, so that it does not end up in a log or a saved output; this stops accidents, not someone with root. The upgrade never prints a link. Whoever can use `sudo` on the server can become the owner, so do not give an agent's account that right.

**Other ways.** The recovery key still claims a server, with `./run claim` below, without a password.

1. As the server's service user, claim from the server. It prints one link.

   **Run as:** the server's service user · **Where:** the server · **sudo:** no, do not use sudo

   ```sh
   ./run claim --key "$HOME/.config/harnessdoctor/owner.key"
   ```
2. Open the link, select **Show my code**, and paste that code into the waiting terminal. The page signs in by itself. On a host without a browser, use `login --recovery-key-file` and the `curl` steps below.

   Without a browser on the host, complete the page with `curl`:

   Paste the whole block, then paste your terminal's code at the prompt. The code is not shown, and it reaches `curl` on standard input, so it stays out of shell history and process lists. The block runs in a subshell: if the prompt is interrupted, the terminal's settings are restored and the cookie file is removed. It ends with a code to paste into the waiting terminal, or says that none came back.

   **Run as:** the server's service user · **Where:** the server · **sudo:** no, do not use sudo

   ```sh
   (
     base=http://127.0.0.1:8812
     tty=$(stty -g) && jar=$(mktemp) || exit 1
     trap 'stty "$tty"; rm -f "$jar"' EXIT
     trap 'exit 130' HUP INT TERM
     csrf=$(curl -s -c "$jar" -b "$jar" $base/login | sed -n 's/.*name="csrf" value="\([^"]*\)".*/\1/p' | head -n 1)
     printf 'Code from your terminal: '; stty -echo || exit 1; read -r code || exit 1; stty "$tty"; echo
     printf %s "$code" | curl -s -c "$jar" -b "$jar" --data-urlencode "csrf=$csrf" --data-urlencode code@- -o /dev/null $base/login
     page=$(curl -s -c "$jar" -b "$jar" $base/login/confirm | sed -n 's/.*<strong><code>\([^<]*\)<.*/\1/p')
     [ -n "$page" ] || { echo 'No code came back: the code you pasted was wrong or has expired.'; exit 1; }
     echo "Paste into the waiting terminal: $page"
     curl -s -c "$jar" -b "$jar" -o /dev/null $base/login/confirm
   )
   ```

The server logs `ownership claimed`, and `/api/health` reports `owned`.

## Signing in

`/login` asks for the owner's username and password. There is one owner account. A server with no owner shows setup instead, and setup is not shown again once an owner exists.

**Choose the password.** The [setup link](#first-claim) chooses it; a session signed in by code can also do so under **Account**. It needs at least 12 characters. Until one is set, `/login` shows the setup command. A server upgraded from an earlier release starts without a password.

The server stores a salted PBKDF2-SHA256 hash in `owner-password.json` (mode 0600) in the `live/` subdirectory of its data directory (the server adds `live/` to the `-data` path). Password attempts are limited to five a minute and twenty an hour for each client address, and thirty a minute and a hundred an hour for the whole server; a refused browser is told how long to wait. The limits are held in memory. Behind a proxy on the server host, such as `tailscale serve`, the client address is the last entry of `X-Forwarded-For`; a proxy that does not add it makes everyone share one address. Where the proxy does add it, one device on its own cannot keep you from signing in with the password; devices that share an address share its limit. This has not been checked against a live `tailscale serve`. Several together, or a program on the server host that forges the header, can use up the server limit; signing in with a code is never limited by it.

**Forgot it, or want it off?** Run the [setup command](#first-claim) again: its link replaces the password and signs every browser out. Or sign in by code and choose a new one under **Account**; a session started by code or recovery key does not need the old password.

**Turning it off.** **Sign out everywhere** also removes the password, and so does revoking the sign-in CLI whose session set it (a later change made while signed in with the password keeps that link). The administrator can instead stop the server, delete `owner-password.json` and start it. Each ends the sessions the password opened. A revocation or a sign-out everywhere holds even if the file could not be removed. A claim of a server with no owner discards any password left over.

**After a leak** of a password or a sign-in CLI, use **Sign out everywhere**, then check **Devices** and revoke every sign-in CLI you do not recognize: signing out does not revoke devices, and someone who was signed in could have added one.

**Sign out** is under **Account**. An ended session returns you to `/login`, which says it expired and brings you back to the page you were on.

Rolling back to a release before 0.5.0 is not supported. If it is done: such a release ignores the password file, so you sign in by code. After upgrading again, the same password works unless **Sign out everywhere** was ever used while a password was set; then the password is refused, even one chosen afterwards, and you sign in by code and choose a new one. If the server reported that **Sign out everywhere** could not remove the password file, that old password may work again after the round trip (from reading the code, not tested): stop the server and delete `live/owner-password.json` under the data directory before upgrading again.

**By code.** If you already have an approved sign-in CLI, run this, open the link it prints, paste its code and then paste the page's code back. A newly installed CLI is approved only from a signed-in browser, so it cannot make the first sign-in.

**Run as:** your own account, outside tmux · **Where:** your own computer · **sudo:** no, do not use sudo

```sh
harnessdoctor login https://SERVER
```

Owner sessions last eight hours and end at a server restart.

## Which credential is safe where

| File | Keep it in | If a program there reads it |
|---|---|---|
| `collector.json` | The account that runs your sessions | It can forge or suppress that host's observations. This risk is accepted. |
| `owner.json` | Your own account on your own computer. Never a seat or service account | It becomes the owner |
| Recovery key | The server's service user | It becomes the owner |
| Password | Your own memory or password manager. Never a file, note or environment an agent can read | It becomes the owner |

Agents in the session account can read the collector profile and control the collector. They can forge or suppress this host's telemetry for **every session attributed to the host**, so treat what a host reports as only as trustworthy as the programs on it. `owner.json` lives only in the operator's own account.

An earlier draft ran the collector under a separate account with read-only tmux sharing (`server-access -r`). That setup is **withdrawn**: tmux refuses a read-only client the commands the collector needs.

## Add devices

Signing in while no collector is paired opens **Connect your first machine** with its command ready, and the overview and attention pages link to it. Otherwise, in the signed-in browser open **Devices**. Each page there is a guide: it shows the install command, then one command for the device, waits for that terminal, takes its code and finishes by itself.

1. First decide which you are setting up, then install:
   - **A collector machine:** run the install command from **Devices**:

     **Run as:** your sessions' account (e.g. `dev`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

     ```sh
     curl -fsSL https://SERVER/install.sh | sh -s -- https://SERVER
     ```

     It verifies the download against SHA256SUMS and offers to add `~/.local/bin` to your PATH.
   - **Your own sign-in CLI:** use no command from the server. Take the CLI from a release, check that its SHA256 matches the published value, then:

     **Run as:** your own account, outside tmux · **Where:** your own computer · **sudo:** no, do not use sudo

     ```sh
     ./FILE install --collector
     ```
2. Choose **Collector** (in the account that runs your sessions) or **My own CLI** (outside tmux, in your own account), and run the command shown.
3. Paste the terminal's code on that page and the page's code into the terminal. For your own CLI, select **Allow** first.
4. `collector pair` then registers the active pane of each tmux session, installs and starts a LaunchAgent or systemd user service, and prints `Collector running, N sessions`. An existing service file is kept. Run it inside the tmux server you want monitored, or pass `--tmux-socket PATH`. `--manual` only pairs. On Linux, enable lingering (command below) to keep the service after logout. The page finishes when the first sessions arrive.

   **Run as:** an administrator, with sudo · **Where:** a Linux collector machine · **sudo:** yes

   ```sh
   sudo loginctl enable-linger YOUR-SESSIONS-ACCOUNT
   ```

`login` refuses to create or use `owner.json` inside tmux, or in an account that holds a collector profile or registered sessions; `--same-account` overrides this if you alone run programs there. `collector --tmux-socket PATH` optionally selects a tmux server by its socket.

A pairing outlives upgrades. To start the background service for one without pairing again:

**Run as:** your sessions' account (e.g. `dev`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

```sh
harnessdoctor collector start
```

If the server has revoked or forgotten the stored credential, `collector pair` renames it to `collector.json.revoked-TIME` and pairs again; the signed-in owner still approves.

## Install the server so it can be upgraded

Keep releases as `/opt/harnessdoctor/releases/VERSION` with `/opt/harnessdoctor/current` linking to the one served, and point the service file at `/opt/harnessdoctor/current/run server ...`. Set `HARNESSDOCTOR_DATA`, `HARNESSDOCTOR_CONFIG` and `HARNESSDOCTOR_SERVICE` in `/etc/harnessdoctor/upgrade.env`, owned by root and not writable by others. The upgrade refuses a service file that does not run `current`. On Linux it also needs `flock`, from util-linux, and refuses to start without it.

Every path the upgrade trusts must be owned by root and not writable by group or others, together with every directory above it: `upgrade.env`, the service file, the service command if any, `BASE`, `BASE/releases`, `BASE/state`, `BASE/backups` and the directory of `harnessdoctor-upgrade`. `BASE` and these directories must not be links. The data directory belongs to the service account and its path must be absolute. The upgrade reads the pairing record as that account (`sudo -u`, or `runuser`) with the new release's `count-pairings`, so that account must be able to run files under `BASE/releases`. It reads the record once before it stops anything: if it cannot, nothing changes and the running server is not stopped. Running the version already selected succeeds only if it is serving; otherwise the script prints how to start it and exits with an error. If a rollback cannot finish, the script says `ROLLBACK FAILED`, deletes nothing and prints the remaining steps.

## Upgrade

**One upgrade at a time on Linux.** The installed command of an earlier release keeps upgrades apart only by making a directory, which some `mkdir` programs let two callers both do. Until the installed command is from a release that holds the file lock, make sure nobody else starts an upgrade. For that first upgrade run the new release's own command from its unpacked folder on the release archive (`sudo sh upgrade.sh /path/to/harnessdoctor-VERSION.zip`): it holds the file lock and while it runs the older installed command cannot be run by its name (it is made non-executable, which does not stop someone who passes it to `sh`). Going back to an earlier release installs its older command again. An upgrade that was killed outright can leave the lock directory `BASE/upgrade.lock` behind and, on Linux, the earlier installed command disabled: once no upgrade is running, remove that directory and, if `/usr/local/bin/harnessdoctor-upgrade` is not executable, run `sudo chmod 755 /usr/local/bin/harnessdoctor-upgrade`.

Server, with SHA256SUMS beside the zip. It backs up, checks health and rolls back by itself.

**Run as:** an administrator, with sudo · **Where:** the server · **sudo:** yes

```sh
sudo harnessdoctor-upgrade harnessdoctor-VERSION.zip
```

The command installs only a release that the release key signed. Put the public key at `/etc/harnessdoctor/release-trust.pub`, owned by root (see [Sign a release](#sign-a-release)). A host whose products share one release key keeps it at `/etc/ac.zeo/trust/release-trust.pub`, which is read first: where anything is there, the other path is not looked at, and a file that root does not own, or that others can write, is refused. Keep the release's `MANIFEST.json` and `MANIFEST.json.sig` beside the zip. The `openssl` on the command's `PATH` must be an OpenSSL 3 that only root can change; the one macOS ships cannot check the signature. An unpacked release folder carries no signature, so with the key installed give the command the zip.

Where the key is not there, the command changes nothing. For the one step onto signed releases, `--allow-unsigned-bootstrap`, given before the archive, installs a release on its checksums alone and says so:

```sh
sudo sh upgrade.sh --allow-unsigned-bootstrap /path/to/harnessdoctor-VERSION.zip
```

The flag never sets an installed key aside, and the Settings page cannot give it. The installed command of release 0.6.6 and earlier checks no signature and does not know the flag. Going back to an unsigned release means taking the key away first and giving the flag.

Collector; its pairing is checked and kept.

**Run as:** your sessions' account (e.g. `dev`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

```sh
harnessdoctor upgrade
```

**Before taking a collector from 0.5.2 back to 0.5.1 or earlier**, if it [follows its tmux server](docs/using.md#keep-the-session-list-current): an older release, while following, removes a hand-registered row whose pane is gone, which 0.5.2 keeps. Do this first, on the collector's machine:

1. Copy the collector's `sessions.json` somewhere safe.
2. Set `"follow": false` in it and wait until the file no longer has `tmuxServer`. Rows that following added leave, and their history leaves the board. Hand-registered rows all stay.
3. Go back to the older release.

Leave following off while the older release runs. Switch it on again after upgrading to 0.5.2.

Sign-in CLI: only from a release whose SHA256 you verify yourself. Neither the server nor `install.sh` replaces it.

**Run as:** your own account, outside tmux · **Where:** your own computer · **sudo:** no, do not use sudo

```sh
./FILE install --collector --replace-sign-in-cli
```

To 0.4.4-hotfix.1: upgrade the server first, then each collector with `harnessdoctor upgrade`; an older server rejects its repository reports. A collector that was stopped with `launchctl bootout` is installed but not started by the upgrade. Start it, on that machine, as the account that runs the sessions, without sudo:

```
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/ac.zeo.harnessdoctor.collector.plist
```

## Upgrade from Settings

Settings, then Updates (`/settings/updates`), can show the latest release and ask for an upgrade with one click. The server itself installs nothing: the button writes a request (a version and a nonce) into the data directory, and a job that runs as root picks it up. The job does not trust any file the service writes. It fetches the release itself from `https://github.com/rodriveracom/harnessdoctor/releases/download`, installs it only if the release's `MANIFEST.json` is signed by the release key and names that very archive, checked in a directory only root can write, and runs `harnessdoctor-upgrade` on it, so the backup, the health check and the rollback are the ones described above. Its progress is in `BASE/state/upgrade-status.json`, which only root can write and the page reads. The page has no part in the check, which the job makes. Upgrades do not replace the installed job: one installed from release 0.6.6 or earlier checks checksums only, so run the `install` command below again, and point the job's watched path at the one in `live/` given further down. A job installed from 0.6.8 or earlier does not read the key at `/etc/ac.zeo/trust/`: run the `install` command again to give it one that does.

The button appears only after an administrator installs the job, once. **Run as:** an administrator, with sudo · **Where:** the server · **sudo:** yes

```sh
sudo install -o root -m 0755 /opt/harnessdoctor/current/upgrade-apply.sh /usr/local/bin/harnessdoctor-upgrade-apply
# The release public key, from whoever holds the release key.
sudo install -o root -m 0644 release-public.pem /etc/harnessdoctor/release-trust.pub
```

Without that key the job installs nothing. Checking the signature needs an `openssl` with Ed25519, as OpenSSL 3 on a current Linux has; the one macOS ships cannot, so there the job refuses and the upgrade is run by hand. By hand, with the key installed, the check still runs: the `openssl` found on the command's `PATH` must be an OpenSSL 3, one that only root can change.

The job needs `perl` on the server, on Linux and on macOS: it reads the request with one open that cannot block and cannot follow a link, which the shell cannot do. macOS includes `perl`; on Debian and Ubuntu it is `perl-base`, which is installed by default; on a minimal image, install it first. Without it the job refuses the request and the page shows "refused" with the reason. It also keeps one apply at a time with `flock` from util-linux where that exists, and with `perl` otherwise.

Then start it when the request appears. On Linux, `/etc/systemd/system/harnessdoctor-upgrade-apply.path`:

```ini
[Path]
PathExists=/var/lib/harnessdoctor/live/upgrade-request.json
[Install]
WantedBy=multi-user.target
```

and `/etc/systemd/system/harnessdoctor-upgrade-apply.service`:

```ini
[Service]
Type=oneshot
ExecStart=/usr/local/bin/harnessdoctor-upgrade-apply
```

then `sudo systemctl enable --now harnessdoctor-upgrade-apply.path`. The request is in `live/` under the server's `-data` directory, which is what `HARNESSDOCTOR_DATA` names; releases up to 0.6.6 had the job and this path look one directory higher, where no request arrives. On macOS, `/Library/LaunchDaemons/ac.zeo.harnessdoctor.upgrade-apply.plist` runs `/usr/local/bin/harnessdoctor-upgrade-apply` with `WatchPaths` set to `/var/lib/harnessdoctor/live/upgrade-request.json`, and is loaded with `sudo launchctl bootstrap system` that file. Use your own `HARNESSDOCTOR_DATA` for the path if it is not the default. Last, tell the page the job is there: `sudo touch /opt/harnessdoctor/state/upgrade-apply.installed`. Delete that file to take the button away.

The job refuses, and says so on the page, a request that is not exactly the shape the server writes, a release that is not newer than the one running, a release without a manifest signed by the release key, a download the manifest does not name, and any file that is a link or belongs to an account other than the one that owns the data directory. Two requests make one upgrade, and a second job waits for the first.

## Sign a release

A signed release is numbered `N.N.N`: the manifest takes no suffix, so a hotfix is the next number.

For the holder of the release key. `scripts/package-release.sh` leaves `dist/MANIFEST.json` beside the release files; sign it and the files it names, with OpenSSL 3, and publish every file of `dist` including the `.sig` files:

**Run as:** the key holder · **Where:** the machine that keeps the key · **sudo:** no

```sh
sh scripts/sign-release.sh dist release-key.pem release-public.pem
```

A key is made once with `openssl genpkey -algorithm ed25519 -out release-key.pem` and its public half with `openssl pkey -in release-key.pem -pubout -out release-public.pem`. Only the public half goes to servers.

## Move the server to a new name

A paired machine keeps working at a new name without pairing again. It signs each request with its own key, the server checks it with the public key it enrolled, and the server's address is not part of what is signed. Old and new names can serve side by side while machines move.

1. Give the new name DNS and a certificate, and route it to the same server, passing the `Host` header unchanged.
2. Restart the server with both names in `-allowed-hosts`, the new one first: `-allowed-hosts new.example.com,old.example.com`. A name that is not listed gets HTTP 403, and setup links use the first. Do not redirect the old name: collectors and read-only keys do not follow redirects.
3. Move each collector, as the account that runs the sessions, without sudo. The installed service names the folder that holds `collector.json`, which need not be the one your shell would choose, so take it from the service. Check that the last command before the restart prints the new name.

   macOS:

   ```sh
   dir=$(plutil -extract EnvironmentVariables.HARNESSDOCTOR_CONFIG_DIR raw "$HOME/Library/LaunchAgents/ac.zeo.harnessdoctor.collector.plist" 2>/dev/null) || dir="$HOME/Library/Application Support/harnessdoctor"
   f="$dir/collector.json"
   cp -p "$f" "$f.before-move"
   sed -i '' 's#https://old\.example\.com#https://new.example.com#' "$f"
   grep -o '"Server":"[^"]*"' "$f"
   launchctl kickstart -k "gui/$(id -u)/ac.zeo.harnessdoctor.collector"
   ```

   Linux:

   ```sh
   unit=ac.zeo.harnessdoctor.collector.service
   dir=$(systemctl --user cat "$unit" | sed -n 's/^Environment="HARNESSDOCTOR_CONFIG_DIR=\(.*\)"$/\1/p')
   f="${dir:-${XDG_CONFIG_HOME:-$HOME/.config}/harnessdoctor}/collector.json"
   cp -p "$f" "$f.before-move"
   sed -i 's#https://old\.example\.com#https://new.example.com#' "$f"
   grep -o '"Server":"[^"]*"' "$f"
   systemctl --user restart "$unit"
   ```

   An install from before the current service names has `harnessdoctor-collector.service` on Linux. If you run the collector some other way, or have changed its service file, edit the `collector.json` in the folder it is started with. To go back, restore the `.before-move` copy and restart.
4. The other stored addresses are held the same way, as `"Server"`, in the folder of the account that owns them: `reader.json` in the account of the program that reads the board (give that program the new address too, where it names one), and `owner.json` in your own account on your own computer, never in the account that runs the sessions.
5. The server does not record which name a machine used, and **Devices** keeps showing the last report it got, from before a restart too, as **Connected** for up to a minute. When every file shows the new name, remove the old one from `-allowed-hosts`, restart the server and note the time. Wait at least two minutes, then look at **Devices**: each collector that is running must have a **Last seen** time later than the restart. One that has not is still using the old name, or is not reporting at all. Put the name back, fix that machine, and repeat. Only when every one has reported since the restart, take down the old route.

Browsers sign in again at the new name, with the same password.

## Health endpoint

A release of 0.6.5 or later carries `health.json`:

```json
{"status":"ok","version":"v0.6.5","commit":"<40-character commit>","released_at":"2026-12-26T00:00:00Z"}
```

`released_at` is the time of the tagged commit. The server itself has no `/health` route: a reverse proxy on the server host serves the file, and only while the server answers. With Caddy, in the site's block, for a [managed install](#install-the-server-so-it-can-be-upgraded) under `/opt/harnessdoctor` (use your own install's directory if it differs):

**Run as:** an administrator · **Where:** the server · **sudo:** yes, to edit the Caddyfile and reload

```
handle /health {
	rewrite * /api/version
	reverse_proxy 127.0.0.1:8812 {
		@up status 200
		handle_response @up {
			root * /opt/harnessdoctor/current
			rewrite * /health.json
			header Cache-Control no-store
			file_server
		}
	}
}
```

`GET /health` then answers 200 with the file of the release that `current` links to, so an upgrade or a rollback changes it with no edit. When the server is down, Caddy answers with its own error. The portable monitor, and a server reached without such a proxy, have no `/health`.

## Delivery and operations

The collector samples every six seconds by default. Set `--interval` to change this. It shares a tmux inventory, batched captures and process census across sessions. Repository scanning is off by default (`harnessdoctor repositories on` turns it on) and runs within the budget in [Using Harnessdoctor](docs/using.md#monitor-repository-work). Load test, on a build host: `HD_LOAD=1 go test -run TestRepositoryLoad -v -timeout 20m`. Capture text, local paths, changed filenames and process arguments stay on the collector. Wire observations contain session IDs, tmux session names where a collector follows its tmux server or discovers sessions (which adds the seat names of mail listeners), classification identifiers, fingerprints, counters, timestamps and Git identifiers, and for a session whose transcript is read its harness version, model, reasoning level and configuration folder (from `~`), plus the folder's config email only with `"configEmail": true`. Usage file identity and byte offsets stay in the collector's durable delivery checkpoints.

The client appends observations to a local Dostoevsky journal before sending a signed batch. Defaults are 64 observations per request, 16 MiB for retained record frames, and a three-minute age trigger. Set `--batch`, `--outbox-bytes` and `--outbox-age` on the collector. The collector coalesces obsolete session snapshots and keeps the latest repository report and retirements; it records skipped offsets so the server can count the gap. It refuses observations that would exceed the queue or checkpoint budget and leaves part of the frame budget for repository clears and retirements. The normal ceiling for allocated journal-directory files, including rewrite headroom, is four times the frame budget plus 8 MiB; held-state files are separate. A translated legacy journal with a migration baseline also reserves twice its checkpoint snapshot limit (the frame budget, clamped to 1–256 MiB) for simultaneous checkpoint generations. After an uncertain checkpoint write it requires reopening the collector before further outbox writes; recovery validates the committed generation before removing abandoned files. An already oversized journal receives a logged, bounded migration allowance for recovery. The collector also keeps 64 MiB of its disk free for acknowledgments, plus the retained journal rewrite and one snapshot cap for translated baseline checkpoints; below that, new observations are refused while recovery proceeds. An ordinary observation the server refuses outright is discarded and counted; a deferred migration fact is retained and blocks its queue until the refusal is resolved. Pending and disconnected devices use the same queue. Idle clients contact the server about every ten seconds. A missing heartbeat for 60 seconds produces one item per collector on the attention page.

For the one-time legacy outbox migration, stop the collector service first and keep it stopped until the command succeeds. As the collector account, run `harnessdoctor collector migrate-outbox --archive /absolute/path/to/new-legacy-archive`, using the same configuration directory and outbox limits as the service. The command freezes and checksums the legacy journal, replays necessary facts to the paired server, and installs a bounded replacement when the journal needs one. It keeps both the archive and the original journal beside the replacement. If interrupted, rerun the same command and archive path while the service remains stopped. An intent file prevents this version of the collector from opening an incomplete cutover; a completion marker records a finished install. Do not start an older collector against the migrated journal; retain the archive and original until the server and deployment have been verified.

The server defaults to 30 days and a 1 GiB journal budget. Configure `-journal-age` and `-journal-bytes` on the server. A trim rewrites the whole journal and the server answers nothing while it runs, so it is rare: over the budget, it cuts to three quarters of it, removing records older than the kept age and, only if the records that remain still take more, the oldest others; where what a rewrite keeps still exceeds the budget, the next waits until the journal has grown by a quarter of the budget; for age alone it waits until the oldest record is more than a tenth past that age (about 33 days with 30) and then removes all that is past it. It checks periodically, preserves the latest projection and sketch anchors, and retains alert delivery state. Give the journal spare disk space for a compaction rewrite. If the projection checkpoint is missing or rejected after compaction, the server rebuilds from the first retained record. `/api/health` and the attention page then report the offset where recovery started, and keep reporting it across restarts: history before that offset is missing. A watch cursor older than retention receives HTTP 410. Refresh the sessions snapshot and watch from its cursor. Keep the server data directory together during backup and restore. Owner access provides sign-out for this browser or all browsers. Sign in again after restarting the server. The CLI status command sends no credential and directs you to sign in on authenticated deployments.

## Build and verify

**Run as:** your build account · **Where:** the build host · **sudo:** no, do not use sudo

```sh
make verify
./scripts/package-release.sh
```

Run `make verify` with Go 1.27+, Rust 1.97+ (with rustfmt and clippy), Node 24 and npm. The gate checks the Rust port against the cases in `contracts/v1`, formatting, vet, race tests and the daemon build, audits the lock against web/lock-audit.tsv, then performs a clean UI installation with lifecycle scripts disabled and builds the static UI. A build host using an offline cache needs tarballs for its OS and architecture. Build a tagged release with `./scripts/package-release.sh` after verification. It emits both the portable release and individual collectors. The supplied base uses the organization's own build host.

If an older and a newer config directory both hold a profile or inventory, install and every other command stop and print the commands to keep one. Nothing is moved or replaced until you choose.
