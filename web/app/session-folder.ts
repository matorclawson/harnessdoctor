// The scanner associates a configured checkout or tmux pane directory, not
// necessarily the directory in which the harness currently performs work.
export function sessionFolderBranch(branch: string): string {
  return `Session folder: ${branch}`;
}
