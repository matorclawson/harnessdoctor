'use client';
import {useState} from 'react';
import {ArrowUpRight,Copy,Check} from 'lucide-react';
function Command({line}:{line:string}){
 const [copied,setCopied]=useState(false);
 return <div className="command"><code>{line}</code><button aria-label={'Copy '+line} onClick={async()=>{try{await navigator.clipboard.writeText(line);setCopied(true);setTimeout(()=>setCopied(false),1500)}catch{setCopied(false)}}}>{copied?<Check size={16}/>:<Copy size={16}/>}</button></div>;
}
export default function Start({demo,split}:{demo:boolean;split?:boolean}){
 const [cli,setCli]=useState('codex');
 return <><h1>Get started</h1>
 {demo&&<p className="reason">You’re viewing demo sessions. To monitor your own work, stop the demo and start Harnessdoctor in live mode.</p>}
 {split?<section className="panel setting"><h2>Connect a host</h2><p>Generate a one-time token, then pair the collector on the machine running your sessions. Compare the confirmation code before you approve it.</p><a href="/collectors">Pair a collector <ArrowUpRight size={14}/></a></section>:<section className="panel setting"><h2>Run the monitor</h2><p>From the extracted release, install once and start the monitor on the host running your coding sessions.</p><Command line="./install"/><Command line="harnessdoctor"/><p>For a portable start, run <code>./run</code> from the release directory.</p></section>}
 <section className="panel setting"><h2>Connect your first session</h2><p>Run this command from the harness’s tmux pane, or add <code>--pane %N</code> from another terminal on the same tmux server.</p><div className="choices">{[['codex','Codex'],['claude-code','Claude Code']].map(([k,n])=><button key={k} onClick={()=>setCli(k)} aria-pressed={k===cli}>{n}</button>)}</div>
 <Command line={'harnessdoctor register --harness '+cli}/><p>The command returns a session link. The live monitor picks up registrations automatically.</p><a href="/sessions">View sessions <ArrowUpRight size={14}/></a></section>
 <section className="panel setting"><h2>Connect an agent</h2><p>Discover commands and read-only API routes as JSON. Register once, then use the returned ID to read the observed status.</p><Command line="harnessdoctor discover"/><a href="/api/discovery">Open discovery JSON <ArrowUpRight size={14}/></a></section></>;
}
