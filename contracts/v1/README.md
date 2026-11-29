# Contracts, version 1

Behaviour every implementation must show, as data. A case never depends on message text: states and rules are closed codes.

## `collector/places.json`: where a session is

Input: inventory `rows` (as stored), the tmux `server` identity and its `panes`. Expected, for each row `id`: the `pane` it is in, or a `rule` saying why none. A row with `rule` `""` was found.

## `collector/times.json`: activity and time in state

Input: successive observations of one session. `activity` is tmux's time of the last output, 0 if unknown. `restart` means the collector is restarted before that step. `lost` means the observation of that step was not stored. Expected after each step: `since` and `activity`.

## `collector/follow.json`: hand-registered rows while following

Input: an `inventory`, the tmux `server` identity and its `panes`; `active` marks the pane its session shows. Expected: the `sessions` rows in order, and the IDs of rows `parked` after a tmux restart until their session is back. A hand-registered row is never removed while the same tmux server runs.

## `collector/records.json`: recording where sessions are

Input: inventory `rows` and, by ID, the `places` a sweep found. Expected: every row's `pane`, `session` and `tmux`. A row changes in all three or in none.

## `collector/captures.json`: a screen that cannot be captured

Input: how capturing failed after tmux listed the pane (`timeout` or `error`). Expected: the `rule`.
