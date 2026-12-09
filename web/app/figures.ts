// A figure is a number, or null where nobody has reported one. Unknown is not
// zero: a total over rows that all have unknown figures is blank, not 0.
export const anyKnown=(values:(number|null)[]):boolean=>values.some(v=>v!==null);
export const countTotal=(values:(number|null)[]):number|''=>anyKnown(values)?values.reduce<number>((n,v)=>n+(v||0),0):'';
