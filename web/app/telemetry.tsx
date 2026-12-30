'use client';
import {useRef,useState} from 'react';
import {Activity,Pause,Play,X} from 'lucide-react';
import {sessionURL} from './urls';

export type Transition = {id:string,name:string,previous:string,next:string,source:string,at:number,position:number};
type Props = {changes:Transition[],cursor:number,status:string};

export function TransitionLog({changes,cursor,status}:Props){
 const dialog=useRef<HTMLDialogElement>(null);
 const [held,hold]=useState<Transition[]|null>(null);
 const rows=held??changes;
 return <>
  <button className="event-button" onClick={()=>dialog.current?.showModal()} aria-haspopup="dialog"><Activity size={15}/> Changes <b>{changes.length}</b></button>
  <dialog className="event-log" ref={dialog} aria-labelledby="event-title" onClose={()=>hold(null)}>
   <header><h2 id="event-title">Session changes</h2><button aria-label="Close changes" onClick={()=>dialog.current?.close()}><X size={18}/></button></header>
   <div className="event-info"><span>{status} · Cursor {cursor}</span><button aria-pressed={!!held} onClick={()=>hold(held?null:changes)}>{held?<Play size={14}/>:<Pause size={14}/>}{held?'Resume':'Pause view'}</button></div>
   <p>Last 100 state changes since opening this board. {held?'The board is still updating.':'Newest first.'}</p>
   {!rows.length&&<p role="status">No state changes yet.</p>}
   <ol>{rows.map(e=><li key={e.position}><a href={sessionURL(e.id)}>
    <time>{e.at?new Date(e.at*1000).toLocaleTimeString([],{hour12:false}):'—'}</time><strong>{e.name}</strong>
    <small>#{e.position}</small><span>{e.previous} → {e.next}</span>
    {e.source&&<small>{e.source}</small>}</a></li>)}</ol>
  </dialog>
 </>
}
