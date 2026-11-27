'use client';
import {useState} from 'react';
import {ArrowUpRight,Copy,Check} from 'lucide-react';
function Command({line}:{line:string}){
 const [copied,setCopied]=useState(false);
 return <div className="command"><code>{line}</code><button aria-label={'Copy '+line} onClick={async()=>{try{await navigator.clipboard.writeText(line);setCopied(true);setTimeout(()=>setCopied(false),1500)}catch{setCopied(false)}}}>{copied?<Check size={16}/>:<Copy size={16}/>}</button></div>;
}
export default function Start({demo,split}:{demo:boolean;split?:boolean}){
 return <><h1>Get started</h1>
 {demo&&<p className="reason">You’re viewing demo sessions. To monitor your own work, stop the demo and start Harnessdoctor in live mode.</p>}
 {split?<section className="panel setting"><h2>Connect a host</h2><p>The collector credential only sends observations and belongs in the account that runs your sessions. Keep the sign-in CLI in an account of your own that no agent or other person uses.</p><p>Install the CLI and pair the collector with this page’s address as the server. Enter the CLI’s code on the sign-in page, paste the page’s code back, then start the collector.</p><Command line="harnessdoctor collector pair https://SERVER"/><Command line="harnessdoctor collector"/><a href="/login">Open sign-in <ArrowUpRight size={14}/></a></section>:<section className="panel setting"><h2>Run the monitor</h2><p>From the extracted release, install once and start the monitor on the host running your sessions.</p><Command line="./install"/><Command line="harnessdoctor"/><p>For a portable start, run <code>./run</code> from the release directory.</p></section>}
 <section className="panel setting"><h2>Register a session</h2><p>Run this in the session’s tmux pane, or add <code>--pane %N</code> from another pane on the same tmux server. Replace none with the name of whatever runs the session, such as codex, claude-code or your own.</p>
 <Command line="harnessdoctor register --harness none"/><p>The command returns a session link. Registrations are picked up automatically.</p><a href="/sessions">View sessions <ArrowUpRight size={14}/></a></section>
 <section className="panel setting"><h2>Machine-readable commands</h2><p>The same steps as JSON, for scripts and agents. Optional.</p><Command line="harnessdoctor discover"/><a href="/api/discovery">Open discovery JSON <ArrowUpRight size={14}/></a></section></>;
}
