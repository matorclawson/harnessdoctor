# hd-watch

A read-only observer of coding-agent seats in tmux. It says, one JSON line at a
time (`hd.seat.observation.v1`), whether each seat is progressing, blocked, spinning,
stuck at a prompt, out of context, idle, or claiming work the host does not show.
It never types into a seat or changes one. It stands alone: no other product is a
dependency, and it takes no outside crates, so it can be folded into another
program as a library (`hd_watch`) without a rewrite.

```
hd-watch watch [--interval 60s] [--ollama-url URL --model NAME] [--out FILE] [--once]
hd-watch fleet-status --json [--ollama-url URL --model NAME]
```

Three tiers, cheapest first:

1. **Every 10 seconds** (`tier1`): reflexes on the last lines of the screen. A prompt that
   waits for a person (`PROMPT_STUCK`, escalate); a used-up context (`CTX_EXHAUSTED`, flush
   the session); an empty queue (`IDLE_CLEAN`, decided here and never sent to a model);
   a closed-out or refused seat, or a dead pane (`ZOMBIE_SPIN`).
2. **Every 30 seconds** (`tier2`): word similarity (Jaccard and cosine, over 0.85 for two
   turns in a row), a collapse in reply length with no write calls, and the host's own
   ground truth: git HEAD and diff, unread mail where it can be counted, and whether the
   vendor transcripts (`~/.claude/projects`, `~/.codex/sessions`) have stopped growing.
3. **On demand, at most once a minute for a seat** (`gate`, `prompt`, `ollama`): only with
   `--ollama-url`, only for a turn the first two tiers left unclear or that claims it is
   done, and not when nothing has changed. The model gets no tools, `think:false`,
   temperature 0 and a JSON Schema for its answer. The screen is fenced between
   `BEGIN_UNTRUSTED_SCREEN_<nonce>` and `END_UNTRUSTED_SCREEN_<nonce>`, with a nonce new at
   every tick, and the host's evidence is outside the fence. The system prompt says that
   waiting on a running local build, test or shell command is progress, not blocked.

Every line carries `tier` (1, 2 or 3), `state`, `claim_matches_evidence`, `blocker`,
`recommended_action` and `evidence_hash` (SHA-256 of the screen tail and the git state).

Not done yet: a count of unread mail (`oai_unread` is empty until a source is wired), a
socket for `--out`, and the other directories vendors keep their logs in.
