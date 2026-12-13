# Harnessdoctor

**Know which of your agent sessions is waiting for you, stuck or idle, without opening every terminal.**

Harnessdoctor watches sessions running in tmux and puts them on one page: what each is doing, since when, and which need attention. A harness is whatever runs a session: Codex, Claude Code, your own program or a plain shell.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/img/sessions-dark.png">
  <img src="docs/img/sessions-light.png" alt="The session overview: counts by harness, sessions that need review and a table of sessions with their states">
</picture>

*Every session on one page, with the ones that need you first.*

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/img/attention-dark.png">
  <img src="docs/img/attention-light.png" alt="The attention queue listing six sessions, among them one awaiting approval, one signed out and one out of quota">
</picture>

*The attention queue: only what needs a person.*

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/img/session-dark.png">
  <img src="docs/img/session-light.png" alt="One session: why it needs attention, its current checkout and its context use">
</picture>

*One session: the reason, the checkout it is in and how full its context is.*

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/img/repository-dark.png">
  <img src="docs/img/repository-light.png" alt="A repository with its worktrees, the sessions in them and open pull requests">
</picture>

*Which session is working in which checkout.*

<img src="docs/img/phone-light.png" alt="The session overview on a phone" width="320">

<sub>Screenshots are from the built-in demo, with made-up sessions and repositories (<code>scripts/readme-screenshots.mjs</code>).</sub>

## Quick start

You need Git, Make, Go 1.22 or later, Node 24 and npm. This builds from source and starts the demo, which touches none of your sessions:

```sh
git clone https://github.com/rodriveracom/harnessdoctor.git
cd harnessdoctor
make web build
bin/harnessdoctor -demo
```

Open <http://127.0.0.1:8812/sessions>.

To watch your own sessions, start it without `-demo`, then run this from the same directory in a session's tmux pane, naming whatever runs it:

```sh
bin/harnessdoctor register --harness codex
```

## What makes it different

- **It reads; it never types.** Nothing is sent into your panes.
- **Screen text stays on the machine.** The collector turns each screen into a state and a short fingerprint and discards the text. The one exception is off until the owner turns it on: an [activity line](docs/using.md#show-what-each-session-is-doing) from each session's transcript. [What is recorded](docs/using.md#what-is-recorded).
- **It says when it does not know.** A screen it cannot read or recognize shows as Unknown, with the reason.
- **Any harness.** If it runs in tmux, it can be listed. Token use and context are read from Codex and Claude Code logs when you point a session at its log.
- **The machine with the sessions needs no open port.** A collector sends signed observations to your server; its credential can send observations and nothing else.
- **Yours to run.** One Go program serves the pages and the API and keeps its own journal on disk. No database server.
- **Repository view on request.** Branches and worktrees, and which have a live session. Off until you turn it on. It reads Git refs; working files are read only when you ask for a check.

```mermaid
flowchart LR
  subgraph work["Machine running the sessions"]
    panes["tmux panes"] -->|"read screen"| collector["collector<br/>classifies, discards text"]
  end
  collector -->|"signed observations over HTTPS"| server["server<br/>journal and pages"]
  server -->|"owner sign-in"| browser["browser"]
```

## Run it across two machines

The collector runs on the machine hosting your sessions and the dashboard on a server. You need a terminal and a browser, and type every step yourself. To set up the server, follow [Start the server](DEPLOYMENT.md); the first sign-in needs only a browser and the server's administrator.

**Which credential goes where.** The collector credential only sends observations and belongs in the account that runs your sessions. Agents in that account can forge or suppress telemetry for every session attributed to the host. The sign-in CLI (`harnessdoctor login`) grants owner access and belongs in an account of your own that no agent or other person uses. See [which credential is safe where](DEPLOYMENT.md#which-credential-is-safe-where).

Sign in to your server (with your username and password once you have chosen them, [how to set them](DEPLOYMENT.md#first-claim)) and open **Devices**. The page guides each step and shows one command at a time:

1. **First choose, then install.** For your own sign-in CLI, use no command from the server: take a release file whose SHA256 you verify.

   For a collector machine:

   **Run as:** your sessions' account (e.g. `dev`) · **Where:** the machine that runs the sessions · **sudo:** no, do not use sudo

   ```sh
   curl -fsSL https://SERVER/install.sh | sh -s -- https://SERVER
   ```

   For your own sign-in CLI:

   **Run as:** your own account, outside tmux · **Where:** your own computer · **sudo:** no, do not use sudo

   ```sh
   ./FILE install --collector
   ```
2. Choose what you are adding and **run the command shown**.
3. **Paste the terminal's code** on the page, then the page's code into the terminal.
4. A collector command then registers your running tmux sessions and starts the collector in the background. Add a later session in its pane, replacing `none` with `codex`, `claude-code` or your own:

The list of sessions is fixed at registration. A collector can instead [follow its tmux server](docs/using.md#keep-the-session-list-current), which also sends tmux session names, so it is off unless you switch it on.

## Documentation

- [Using Harnessdoctor](docs/using.md): registration, repositories, page addresses, API and building
- [Run a server](DEPLOYMENT.md): first claim, credentials and upgrades
- [Agent onboarding](AGENTS.md)
- [What has been verified, and what is still open](ACCEPTANCE.md)
- [Changelog](CHANGELOG.md)

## Limits

- Registration needs a tmux pane. A plain shell works inside tmux.
- Token usage is read from Codex and Claude Code logs. A session without a readable token log can show as unknown.
- The ENG-UK verification gate covers cooperating host-lock jobs and accidental writes; it does not protect its source, scratch or receipts from unrelated processes running as the same account. Separate macOS users per seat (item 9) are the intended boundary against hostile code in another seat; the gate does not establish that separation.

## License

Open source under [MIT](LICENSE) · Dreamhuggers Pte. Ltd., Singapore. Third-party components keep their own terms: [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
