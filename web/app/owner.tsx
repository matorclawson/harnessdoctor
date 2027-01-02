'use client';
import type {PageData} from './board';
import {useEffect,useState,type FormEvent} from 'react';
import {Activity,ShieldCheck,Monitor,KeyRound} from 'lucide-react';

type Access={pairing:boolean,oidc:boolean,owner:boolean,user:string,devices:{id:string,at:number,revoked:boolean,reader:boolean,next:number}[],sessions:number,scanning:boolean,version:string};
// Once sign-out starts, its own redirect wins over the live feed's sign-in redirect.
export let signingOut=false;
async function change(action:string,data:object){
 const r=await fetch('/api/owner/'+action,{method:'POST',headers:{'Content-Type':'application/json','X-HD-Action':'1'},body:JSON.stringify(data)});
 if(!r.ok)throw Error(r.status===429?'Too many attempts. Try again later.':await r.text()||'Request failed');return r;
}
function Credentials({action}:{action:'login'|'setup'|'password'}){
 const [error,setError]=useState(''),[busy,setBusy]=useState(false);
 async function submit(e:FormEvent<HTMLFormElement>){
  e.preventDefault();setBusy(true);setError('');
  try{await change(action,Object.fromEntries(new FormData(e.currentTarget)));
   const next=new URLSearchParams(location.search).get('next')||'/sessions';
   const target=new URL(next,location.origin);
   location.replace(target.origin===location.origin?target.href:'/sessions');
  }catch(e){setError((e as Error).message);setBusy(false)}
 }
 return <form className="credentials" onSubmit={submit}>
 {action==='setup'&&<label>Setup code<input name="code" autoComplete="one-time-code" required type="password"/></label>}
 {action!=='password'&&<label>Username<input required name="user" autoComplete="username" maxLength={80}/></label>}
 {action==='password'&&<label>Current password<input required name="current" type="password" autoComplete="current-password"/></label>}
 <label>{action==='login'?'Password':'New password'}<input required name="password" type="password" autoComplete={action==='login'?'current-password':'new-password'} minLength={action==='login'?1:12} maxLength={256}/></label>
 {action!=='login'&&<small>Use at least 12 characters. Changing your password ends all browser sessions.</small>}
 {error&&<p role="alert">{error}</p>}
 <button disabled={busy}>{busy?'Checking…':action==='login'?'Sign in':action==='setup'?'Create owner account':'Change password'}</button>
 </form>
}
export function SignIn({setup,reset,oidc}:{setup:boolean,reset:boolean,oidc:boolean}){
 useEffect(()=>{if(localStorage.getItem('hd-theme')==='Dark')document.documentElement.dataset.zeoTheme='dark'},[]);
 return <div className="owner-entry"><section className="panel setting"><a className="brand" href="/"><span className="emblem"><Activity size={17}/></span>Harnessdoctor</a><h1>{reset?'Account recovery':setup?'Set up this monitor':'Sign in'}</h1>
 {reset?<><p>This monitor uses a local owner account. Ask the operator to recover access on the host. This page cannot reset local credentials.</p><a href="/login">Return to sign in</a></>:<>
 <p>{setup?'Enter the one-time code from the server terminal to claim this monitor.':oidc?'Use your authorized OpenPassword account.':'Use the owner account for this monitor.'}</p>
 {oidc?<a className="identity-link" href="/login/openpassword">Continue with OpenPassword</a>:<Credentials action={setup?'setup':'login'}/>}
 {!setup&&<p><a href="/login/reset">Recover access</a></p>}</>}</section></div>
}
function Updates({access}:{access:Access}){
 const [result,set]=useState(''),[checking,busy]=useState(false);
 async function verify(){
  busy(true);
  try{
   const r=await fetch('/api/owner/verify-update',{method:'POST',headers:{'Content-Type':'application/json','X-HD-Action':'1'},body:'{}'});
   if(!r.ok)throw Error(r.status===409?await r.text():'Owner verification required.');
   const info=await r.json();set('Verified '+info.version+' · '+info.manifestSha256);
  } catch(e){set((e as Error).message)} finally{busy(false)}
 }
 return <><section className="panel setting"><h2><ShieldCheck size={17}/> Release verification</h2>
 <p>Installed version <code>{access.version}</code></p><p>Check the staged manifest signature and all platform archive hashes against the host trust key.</p>
 <button disabled={checking||!access.owner} onClick={()=>void verify()}>{checking?'Verifying…':'Verify staged release'}</button>
 <p role="status">{access.owner?result:'Sign in as the owner to verify a release.'}</p></section>
 <section className="panel setting"><h2>Deployment and rollback</h2><p>This source candidate cannot activate releases. Nonlinear owns host checks, the current release and rollback.</p>
 <button disabled>Activate verified release</button> <button disabled>Roll back</button></section></>
}
export function Management({devices,health}:{devices:boolean,health:PageData['health']}){
 const [v,set]=useState<Access>(),[error,fail]=useState(''),[leaving,setLeaving]=useState(false);
 const refresh=()=>fetch('/api/owner',{cache:'no-store'}).then(r=>{if(!r.ok)throw Error('Sign in to continue');return r.json()}).then(set).catch(e=>fail(e.message));
 useEffect(()=>{void refresh();const t=setInterval(refresh,10000);return()=>clearInterval(t)},[]);
 const perform=async(action:string,id='')=>{const out=action==='logout'||action==='logout-all';if(out){if(signingOut)return;signingOut=true;setLeaving(true)}try{await change(action,{id});if(out)location.replace('/login');else void refresh()}catch(e){if(out){signingOut=false;setLeaving(false)}fail((e as Error).message)}};
 if(!v)return <p role="status">{error||'Reading monitor settings…'}</p>;
 const tab=location.pathname.split('/')[2]||'about';
 return <div className="management"><h1>{devices?'Devices':'Settings'}</h1>
 {error&&<p role="alert">{error}</p>}
 {!devices&&<div className="tabs">{['about','general','security','updates'].map(t=><a className={t===tab?'current':''} key={t} href={'/settings/'+t}>{t[0].toUpperCase()+t.slice(1)}</a>)}</div>}
 {devices?<><section className="panel setting"><h2><Monitor size={17}/> Collectors and readers</h2>
 {v.devices.map(d=><div className="device-row" key={d.id}><strong>{d.id} · {d.reader?"Reader":"Collector"}</strong><span>{d.revoked?'Revoked':d.at?'Last seen '+new Date(d.at*1000).toLocaleString():'Awaiting first report'}</span>
 {!d.revoked&&v.owner&&<button onClick={()=>{if(confirm('Revoke '+d.id+' and remove its live data?'))void perform('revoke',d.id)}}>Revoke</button>}</div>)}
 {!v.devices.length&&<p>No devices have been configured.</p>}</section>
 {v.pairing?<PairDevice/>: <section className="panel setting"><h2><KeyRound size={17}/> Connect a host</h2><p>Generate the collector key on its own host. Add only the printed public key to the receiver’s collectors list, then restart the receiver.</p><code>harnessdoctor keygen --key "$SERVICE_STATE/collector.key"</code><p>Keep the private key on that host. See the signed collector instructions in README.md for the tunnel and server key.</p></section>}</>:
 tab==='security'?<>{v.pairing&&<Sharing/>}<section className="panel setting"><h2><ShieldCheck size={17}/> Owner access</h2>{v.owner?<><p>Signed in as {v.user} · {v.sessions} active browser sessions</p><div className="device-row"><button disabled={leaving} onClick={()=>perform('logout')}>Sign out</button><button disabled={leaving} onClick={()=>perform('logout-all')}>Sign out everywhere</button></div></>:<p>Local monitor. To require owner sign-in, start the server with <code>--owner "$SERVICE_STATE/owner.json"</code>.</p>}</section>{v.owner&&!v.oidc&&<section className="panel setting"><h2>Change password</h2><Credentials action="password"/></section>}</>:
 tab==='general'?<section className="panel setting"><h2>Repository scanning</h2><p>Scanning is {v.scanning?'on':'off'} on this monitor. Change it on the machine that owns the checkouts.</p><code>harnessdoctor repositories {v.scanning?'off':'on'}</code><p>Check a working tree manually from inside it with <code>harnessdoctor repositories check</code>.</p></section>:
 tab==='updates'?<Updates access={v}/>:  <section className="panel setting"><h2>About</h2><p>Version {health.version||v.version}{health.collectorVersion && <> · Newest collector {health.collectorVersion}</>} · Rust telemetry engine · {health.demo?'Demo sessions':'Host observation'}</p>
 <p>Release checksum <code style={{overflowWrap:'anywhere'}}>{health.release||'not recorded'}</code></p>
 <p>Last upgrade · {health.upgraded||'none recorded'}</p><p>Session and repository telemetry is read only. Screen contents stay on the collector.</p><a href="/devices">View devices</a></section>}</div>
}

function PairDevice(){
 const [code,setCode]=useState(''),[review,setReview]=useState<{role:string,id:string,public:string,expires:number}>(),[answer,setAnswer]=useState(''),[error,setError]=useState(''),[busy,setBusy]=useState(false);
 async function submit(e:FormEvent){
  e.preventDefault();setBusy(true);setError('');
  try{
   if(review)setAnswer((await (await change('pair-approve',{code,public:review.public})).json()).code);
   else setReview(await (await change('pair-review',{code})).json());
  }catch{setError('Check the code and try again. The request may have expired.')}finally{setBusy(false)}
 }
 return <section className="panel setting"><h2><KeyRound size={17}/> Connect a device</h2>
 {!review&&<p>Run <code>harnessdoctor collector pair</code> or <code>harnessdoctor reader pair</code> on the device. Enter its 12-character code here.</p>}
 <form onSubmit={submit}>
 {!review?<input aria-label="Device code" autoComplete="off" required pattern="[a-f0-9]{12}" value={code} onChange={e=>setCode(e.target.value.trim().toLowerCase())}/>:
 <><strong>{review.id} · {review.role}</strong><p>{review.role==='reader'?'Can read the fleet board.':'Can publish telemetry.'} Expires at {new Date(review.expires*1000).toLocaleTimeString()}.</p>
 {answer?<><p>Enter this one-time response on the requesting device.</p><code>{answer}</code></>:<><p>Compare this public key with the device before approving.</p><code style={{overflowWrap:'anywhere'}}>{review.public}</code></>}</>}
 {error&&<p role="alert">{error}</p>}
 {!answer&&<button disabled={busy}>{review?'Approve device':'Review device'}</button>}
 {review&&<button disabled={busy} type="button" onClick={()=>{setReview(undefined);setAnswer('');setCode('');setError('')}}>{answer?'Done':'Back'}</button>}
 </form></section>
}

function Sharing(){
 const [on,setOn]=useState<boolean>(),[error,fail]=useState('');
 useEffect(()=>{fetch('/api/activity').then(r=>r.json()).then(data=>setOn(data.on)).catch(()=>fail('Unable to check activity settings.'))},[]);
 async function toggle(){
  if(!on&&!confirm('Allow short excerpts from opted-in collectors? Even filtered text may include private information.'))return;
  try{await change('activity',{on:!on});setOn(!on);fail('')}catch{fail('Unable to update sharing.')}
 }
 return <section className="panel setting"><h2><Activity size={17}/> Live activity lines</h2>
 <p>Only collectors with sharing enabled can send excerpts. Lines expire after two minutes and stay out of history and reader responses. Restarting the server turns sharing off.</p>
 {on!==undefined&&<button onClick={toggle}>{on?'Stop sharing':'Allow activity lines'}</button>}{error&&<p role="alert">{error}</p>}</section>
}
