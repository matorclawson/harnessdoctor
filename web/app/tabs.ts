// Which tab of the Sessions page a state belongs to. A session whose process has
// stopped is dead, not waiting for anyone: it has its own tab so that dozens of them
// never bury the live seats that work, idle or need input.

export type Band = 'attention' | 'working' | 'idle-ok' | 'unknown' | 'stopped';

/** The band of a state: the tab it is counted in. Offline sessions have a tab of their own, kept apart by the caller. */
export function band(state: string): Band {
  if (state === 'gone') return 'stopped';
  if (state === 'no-runner' || state === 'offline') return 'unknown';
  return state === 'working' || state === 'idle-ok' || state === 'unknown' ? state : 'attention';
}

/** Offline sessions are left out of the main list until their own tab is chosen or a search is typed; stopped ones only ever appear under Stopped. */
export const apart = (state: string) => state === 'offline' || state === 'gone';

/** The tab a state is listed under: its own for the two kinds kept apart, else its band. */
export const tabOf = (state: string) => (state === 'offline' ? 'offline' : band(state));

/** Whether the list under `tab` holds a session of this state, given whether a search is typed. */
export function inTab(tab: string, state: string, searching: boolean): boolean {
  // A stopped process is dead: it is never in the main list, not even when a search is typed.
  if (state === 'gone') return tab === 'stopped';
  if (apart(state)) return tab === tabOf(state) || (tab === 'all' && searching);
  // A pill for one reason names the state itself.
  return tab === 'all' || band(state) === tab || state === tab;
}
