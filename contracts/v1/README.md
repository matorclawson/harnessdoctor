# Contracts, version 1

Behaviour every implementation must show, as data. A case never depends on message text: states and rules are closed codes.

## `collector/places.json`: where a session is

Input: inventory `rows` (as stored), the tmux `server` identity and its `panes`. Expected, for each row `id`: the `pane` it is in, or a `rule` saying why none. A row with `rule` `""` was found.

## `collector/times.json`: activity and time in state

Input: successive observations of one session. `activity` is tmux's time of the last output, 0 if unknown. `restart` means the collector is restarted before that step. Expected after each step: `since` and `activity`.
