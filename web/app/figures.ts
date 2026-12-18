// A figure is a number, or null where nobody has reported one. Unknown is not
// zero: a total over rows that all have unknown figures is blank, not 0.
export const anyKnown=(values:(number|null)[]):boolean=>values.some(v=>v!==null);
export const countTotal=(values:(number|null)[]):number|''=>anyKnown(values)?values.reduce<number>((n,v)=>n+(v||0),0):'';

// The open pull request list of a GitHub repository, or nothing for anything but a plain owner/name.
export const pullsURL=(slug:string):string|undefined=>/^(?!\.+\/)[A-Za-z0-9_.-]+\/(?!\.+$)[A-Za-z0-9_.-]+$/.test(slug)?'https://github.com/'+slug+'/pulls?q=is%3Apr+is%3Aopen':undefined;
