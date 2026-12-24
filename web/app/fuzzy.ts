// Ranking for the Cmd+K search. It runs in the page: nothing typed leaves it.

export type Item = {title: string; detail: string; href: string};

const words = (s: string) => s.toLowerCase().split(/[^\p{L}\p{N}]+/u).filter(Boolean);

// Whether b is a with one letter changed, added, dropped or swapped with its neighbour.
function oneTypo(a: string, b: string): boolean {
  if (Math.abs(a.length - b.length) > 1) return false;
  let i = 0;
  while (i < a.length && a[i] === b[i]) i++;
  return a.slice(i + 1) === b.slice(i + 1) || a.slice(i + 1) === b.slice(i) || a.slice(i) === b.slice(i + 1)
    || (a[i] === b[i + 1] && a[i + 1] === b[i] && a.slice(i + 2) === b.slice(i + 2));
}

// The letters of q, in order, within one word.
function within(q: string, word: string): boolean {
  let at = 0;
  for (const c of word) if (c === q[at]) at++;
  return at === q.length;
}

// How well one typed word matches: 0 is no match.
function match(q: string, text: string, parts: string[], forgive: boolean): number {
  if (parts.some(w => w.startsWith(q))) return 8;
  if (text.includes(q)) return 6;
  if (!forgive) return 0;
  // Short words match too much to be forgiven.
  if (q.length >= 4 && parts.some(w => oneTypo(q, w) || oneTypo(q, w.slice(0, q.length)))) return 3;
  if (q.length >= 3 && parts.some(w => w[0] === q[0] && within(q, w))) return 2;
  return 0;
}

/** The items that match every typed word, best first; a match in the title counts double. */
export function rank<T extends Item>(query: string, items: T[], limit = 12): T[] {
  const typed = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (!typed.length) return items.slice(0, limit);
  // A word that is found as typed somewhere is not a typo: "codex" must not also bring up "code".
  const forgive = typed.map(q => !items.some(i => (i.title + ' ' + i.detail).toLowerCase().includes(q)));
  const found: {item: T; score: number; at: number}[] = [];
  items.forEach((item, at) => {
    const title = item.title.toLowerCase(), detail = item.detail.toLowerCase();
    const titleParts = words(title), detailParts = words(detail);
    let score = 0;
    for (const [n, q] of typed.entries()) {
      const best = Math.max(2 * match(q, title, titleParts, forgive[n]), match(q, detail, detailParts, forgive[n]));
      if (!best) return;
      score += best;
    }
    found.push({item, score, at});
  });
  return found.sort((a, b) => b.score - a.score || a.at - b.at).slice(0, limit).map(f => f.item);
}
