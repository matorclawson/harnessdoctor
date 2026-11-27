// Server-rendered pages use the app's icons: write them as one SVG sprite.
import { writeFileSync } from 'node:fs';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { Activity, ChevronRight, Fingerprint, FolderGit2, House, KeyRound, Layers3, Menu, Radio, Settings2, Terminal } from 'lucide-react';

const icons = { activity: Activity, chevron: ChevronRight, feed: Fingerprint, repositories: FolderGit2, house: House, layers: Layers3, menu: Menu, devices: Radio, settings: Settings2, terminal: Terminal, account: KeyRound };
const symbols = Object.entries(icons).map(([id, Icon]) => {
  const inner = renderToStaticMarkup(createElement(Icon)).replace(/^<svg[^>]*>/, '').replace(/<\/svg>$/, '');
  if (!inner) throw Error('empty icon ' + id);
  return `<symbol id="${id}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${inner}</symbol>`;
});
writeFileSync('out/nav-icons.svg', `<svg xmlns="http://www.w3.org/2000/svg">${symbols.join('')}</svg>`);
