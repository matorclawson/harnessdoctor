'use client';
import {Search} from 'lucide-react';
import {useEffect, useRef, useState} from 'react';
import {rank, type Item} from './fuzzy';

const keys: [string, string][] = [['⌘K, Ctrl+K or /', 'Search and jump'], ['↑ and ↓', 'Choose a result'], ['Enter', 'Open it'], ['Esc', 'Close'], ['F','Filter sessions or repositories'],['?', 'Show these shortcuts']];

/** The search dialog and its trigger. A native modal dialog keeps focus inside and gives it back on closing. */
export default function Palette({items}: {items: Item[]}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const results = useRef<HTMLUListElement>(null);
  const [query, setQuery] = useState(''), [at, setAt] = useState(0), [help, setHelp] = useState(false);
  const found = help ? [] : rank(query, items);
  const chosen = Math.min(at, Math.max(0, found.length - 1));
  const open = (shortcuts: boolean) => {
    setHelp(shortcuts); setQuery(''); setAt(0);
    if (!dialog.current?.open) dialog.current?.showModal();
    results.current?.scrollTo(0, 0);
  };
  useEffect(() => {
    function key(ev: KeyboardEvent) {
      if (ev.isComposing) return;
      if ((ev.metaKey || ev.ctrlKey) && ev.key.toLowerCase() === 'k') {
        ev.preventDefault();
        if (dialog.current?.open) dialog.current.close(); else open(false);
        return;
      }
      // A plain key is typing wherever something can be typed into.
      if (ev.metaKey || ev.ctrlKey || ev.altKey || dialog.current?.open || (ev.target as Element).closest('input,textarea,select,[contenteditable]')) return;
      if (ev.key === '/' || ev.key === '?') {
        ev.preventDefault();
        open(ev.key === '?');
      }
    }
    addEventListener('keydown', key);
    return () => removeEventListener('keydown', key);
  }, []);
  return <>
    <button type="button" className="palettetrigger" onClick={() => open(false)} aria-label="Search" aria-keyshortcuts="Meta+K Control+K /">
      <Search size={14} aria-hidden="true"/><span>Search</span><kbd>⌘K</kbd>
    </button>
    {/* A press on the backdrop lands on the dialog itself. */}
    <dialog ref={dialog} className="palette" aria-label={help ? 'Keyboard shortcuts' : 'Search'} onClick={ev => { if (ev.target === ev.currentTarget) ev.currentTarget.close(); }}>
      {help ? <div className="shortcuts"><h2>Keyboard shortcuts</h2><dl>{keys.map(([k, does]) => <div key={k}><dt><kbd>{k}</kbd></dt><dd>{does}</dd></div>)}</dl><form method="dialog"><button autoFocus>Close</button></form></div> : <>
        <input autoFocus role="combobox" aria-expanded="true" aria-controls="palette-results" aria-activedescendant={found.length ? 'palette-' + chosen : undefined} aria-label="Search pages, sessions and repositories" placeholder="Search pages, sessions and repositories…" value={query}
          onChange={e => { setQuery(e.target.value); setAt(0); results.current?.scrollTo(0, 0); }}
          onKeyDown={e => {
            if (e.nativeEvent.isComposing) return;
            if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
              e.preventDefault();
              if (!found.length) return;
              const next = (chosen + (e.key === 'ArrowDown' ? 1 : found.length - 1)) % found.length;
              setAt(next);
              const list = results.current;
              const option = list?.children[next];
              if (list && option) {
                const row = option.getBoundingClientRect(), viewport = list.getBoundingClientRect();
                list.scrollTop += Math.min(0, row.top - viewport.top) || Math.max(0, row.bottom - viewport.bottom);
              }
            } else if (e.key === 'Enter' && found[chosen]) {
              e.preventDefault();
              dialog.current?.close();
              location.assign(found[chosen].href);
            }
          }}/>
        <ul ref={results} id="palette-results" role="listbox">{found.map((item, i) => <li key={item.href} id={'palette-' + i} role="option" aria-selected={i === chosen} onMouseMove={() => setAt(i)}><a href={item.href} tabIndex={-1}><span>{item.title}</span><small>{item.detail}</small></a></li>)}</ul>
        {!found.length && <p role="status">No matches</p>}
      </>}
    </dialog>
  </>;
}
