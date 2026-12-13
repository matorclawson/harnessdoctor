// Escape clears only the focused search, and never interrupts IME composition.
export function clearSearchOnEscape(event: {key:string; nativeEvent:{isComposing:boolean}; preventDefault:()=>void}, clear:()=>void) {
  if (event.key === 'Escape' && !event.nativeEvent.isComposing) {
    event.preventDefault();
    clear();
  }
}
