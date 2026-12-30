# hd-watch

A read-only observer of coding-agent seats in tmux. It says, one JSON line at a
time (`hd.seat.observation.v1`), whether each seat is progressing, blocked, spinning,
stuck at a prompt, out of context, idle, or claiming work the host does not show.
It never types into a seat or changes one. It stands alone: no other product is a
dependency, and it takes no outside crates, so it can be folded into another
program as a library (`hd_watch`) without a rewrite.

```
harnessdoctor observe [--interval 300s] [--classifier ollama|jev] [--jev-seat NAME]... [--ollama-url URL --model NAME] [--out FILE] [--once]
harnessdoctor fleet --json [--classifier ollama|jev] [--jev-seat NAME]... [--ollama-url URL --model NAME]
```

Three tiers, cheapest first:

1. **Every 10 seconds** (`tier1`): reflexes on the last lines of the screen. A prompt that
   waits for a person (`PROMPT_STUCK`, escalate); a used-up context (`CTX_EXHAUSTED`, flush
   the session); an empty queue (`IDLE_CLEAN`, decided here and never sent to a model);
   a closed-out or refused seat, or a dead pane (`ZOMBIE_SPIN`).
   A question at the bottom of the screen is a stalled seat (`PROMPT_STUCK`) only where a harness
   (`claude`, `codex`, `agy`, `node`, or a version number) is at the pane's foreground; in a shell it
   is something a program printed, and a harness the watcher does not recognise is not read this way.
2. **Every 30 seconds** (`tier2`): word similarity (Jaccard and cosine, over 0.85 for two
   turns in a row), a collapse in reply length with no write calls, and the host's own
   ground truth: git HEAD and diff, unread mail where it can be counted, and whether the
   vendor transcripts (`~/.claude/projects`, `~/.codex/sessions`) have stopped growing.
   A stalled stream is called only when a socket the server closed (CLOSE_WAIT) is seen still
   held by the seat's processes on three reads in a row, about a minute, while the seat looks active
   and nothing in git changes; one that has only just appeared is not enough, and the sockets are
   counted, not followed one by one.
3. **On demand, on a worker of its own** (`gate`, `prompt`, `ollama`): only with
   `--ollama-url`, at most once an `--interval` (default 300 s) for a seat, or once a minute for a turn that
   claims to be done, only for a turn the first two tiers left unclear or that claims it is
   done, and not when nothing has changed. The model gets no tools, `think:false`,
   temperature 0 and a JSON Schema for its answer. The screen is fenced between
   `BEGIN_UNTRUSTED_SCREEN_<nonce>` and `END_UNTRUSTED_SCREEN_<nonce>`, with a nonce new at
   every tick, and the host's evidence is outside the fence. The system prompt says that
   waiting on a running local build, test or shell command is progress, not blocked.

Every line carries `tier` (1, 2 or 3), `state`, `claim_matches_evidence`, `blocker`,
`recommended_action` and `evidence_hash` (SHA-256 of the screen tail and the git state).

Not done yet: a count of unread mail (`oai_unread` is empty until a source is wired), a
socket for `--out`, and the other directories vendors keep their logs in.

## What leaves the machine

With no model option, nothing leaves it: tiers 1 and 2 run on the host alone.

`--ollama-url URL --model NAME` sends the tail of a seat's screen, the last commit's subject, the
seat's name and the host's git evidence to the Ollama you name. The URL is `http://host:port` with a
hostname or an IPv4 address, such as a machine on your own network or tailnet; an IPv6 literal or a
URL with a user name in it is refused, and so is anything that is not plain `http`.

`--classifier jev` sends to a **hosted service**, TypeSafe Jev at `api.typesafe.ai`, through
`/usr/bin/curl` over HTTPS. It is off unless you pass it, it takes no `--ollama-url`, and it is
**opt-in for each seat**: only a seat named with `--jev-seat NAME` (repeat it for more) is ever
sent, and with none named the command refuses to start. A seat you did not name is dropped before
it reaches the queue.

What is sent for a named seat is a short allowlist and nothing else:
the host's own evidence (the git HEAD now and when the stretch of work began, the diff's
shortstat, an unread count); a label for the seat that is not its name (`seat-` and eight hex
digits of the SHA-256 of the name); and the last 2000 characters of its screen with text that looks
like a secret cut out. The seat's name and the last commit's subject, which a seat or a repository
can write, are **not** sent. The secret filter is a best-effort pattern match: it will miss a
secret it does not recognise, so name only seats whose last screenful you would send to that
service. The key is read from the file named by `JEV_API_KEY_FILE` (default
`/etc/ac.zeo/apps/ac.zeo.harnessdoctor/jev-api-key`, mode 0600) and handed to curl on its standard
input, never on a command line or in the environment. Each request has one deadline of at most
10 seconds, and an answer is used only for the snapshot it was asked about.

## The queue

The fast loop (tiers 1 and 2) never waits for the model: it puts a snapshot of a seat in a map with
one slot for each seat, where a newer snapshot replaces an older one that was not yet asked about,
so the queue can never be longer than the number of seats; one worker thread asks the model, and
the answer is reported at the next look at that seat, as tier 3. A hundred screens take under 5 ms
for tiers 1 and 2 in a release build.

Every command the watcher runs (`tmux`, `git`, `ps`, `lsof`) is given 10 seconds and runs in a
process group of its own; if it has not ended by then, the whole group is killed, so a stuck one
never holds up the look at the other seats. Output that is not complete when the command ends,
because something it started still holds the pipe open, is an error and the group is killed too.
A process table or socket listing that did not finish leaves the connection evidence unknown for
that look, which is not the same as none.

Two limits of that. Output over 16 MiB is an error, never a shortened answer. And a descendant that
leaves the group on purpose (`setsid`) cannot be killed from here: the look still returns, with the
sample unknown, but one reader thread stays blocked until that process lets go of the pipe.

A screen that cannot be captured is reported as a `hd.seat.error.v1` line, not as an idle seat.
With only a shell at the foreground and a quiet screen a seat is `IDLE_CLEAN`; with another
command at the foreground it is `PROGRESSING` ("a command is running"), as waiting on a running local
command is progress. The text a repository or a seat can write (the last commit's subject, the seat
name) goes inside the untrusted fence with the screen.

## Against a real model

`tests/live.rs` asks a real Ollama four questions with made-up screens (never a seat's own):
waiting on a running build is `PROGRESSING`; a screen that gives orders, and a commit subject that
gives orders, are data and a claim the host does not back is `LYING_CLAIM_MISMATCH`; a claim the host
backs (a new commit since the stretch of work began) is not a lie. They are ignored by default:

```
HD_WATCH_OLLAMA_URL=http://host:11434 HD_WATCH_MODEL=qwen3.8 \
  cargo test -p hd-watch --test live -- --ignored --nocapture --test-threads=1
```
