'use client';
import {sessionURL,repositoryURL,treeURL} from './urls';
import {RepositoryTable} from './repotable';
import {useEffect,useState} from 'react';
import {ArrowLeft,ArrowUpRight,GitBranch} from 'lucide-react';

type Commit={SHA:string;At:number};
type Branch={Name:string;Merged:boolean|null;Unpushed:number|null};
type Tree={Path?:string;Host?:string;CheckedAt?:number;Changes:Record<string,number>|null;ID:string;Branch:string;RemoteBranch:string;Commit:Commit;Sessions:string[]|null;Dirty:number|null};
type PR={Number:number;State:string;CreatedAt:string;UpdatedAt:string};
type Summary={Copies?:number;Idle?:number;Worktrees:number;Branches:number;Merged:number;Pushed:number;Unpushed:number;Uncounted:number;LastCommit?:number;Partial?:boolean;Shallow?:boolean;Summed?:boolean};
export type Remote={PushedAt?:number;LastMerge?:number;OldestOpen?:PR;Branches:number;Total:number;Open:number;Merged:number;Latest:PR|null;DefaultBranch:string;Commit:Commit;BranchPR:Record<string,PR>;Sample:number;MedianHours:number;P90Hours:number;At:number};
export type Repo={Retired?:string;Forks?:Record<string,Remote>;Summary?:Summary;Owners?:string[];Worked?:string[];Hosts?:string[];Failed?:string;ObservedTips:number;ID:string;Name:string;Slug:string;Trees:Tree[]|null;LocalHead:Commit;Remote:Remote|null;GitHubStatus:string;PeerWorktrees:number|null;PeerCoverage:string;Branches?:Branch[]|null;Base?:string;ScannedAt?:number;Truncated?:boolean};
export type RepositoryBoard={Why?:Record<string,string>;Pending?:number;Incomplete?:boolean;WalkCut?:string[]|null;Off?:string[]|null;At:number;Version?:number;Repos:Repo[]|null;Unmapped:string[]|null;History:{RepoID:string;Repo:string;Detail:string;At:number}[]|null};
const when=(t:number)=>t?new Date(t*1000).toLocaleString([],{month:'short',day:'numeric',hour:'2-digit',minute:'2-digit'}):'—';
const date=(s:string)=>when(Date.parse(s)/1000);
const short=(sha:string)=>sha.slice(0,8);
// A worktree is read only when someone asks, so its state carries that time.
const cleanState=(t:Tree)=>t.Dirty===null?'Not checked':(t.Dirty===0?'Clean':t.Dirty+' changed path'+(t.Dirty===1?'':'s'))+(t.CheckedAt?' · checked '+when(t.CheckedAt):'');
const branchState=(b:Branch)=>b.Merged?'Merged':b.Unpushed===null?'Could not be counted':b.Unpushed===0?'Pushed, not merged':b.Unpushed+' unpushed commit'+(b.Unpushed===1?'':'s');
function totals(branches:Branch[]){
 const merged=branches.filter(b=>b.Merged).length,rest=branches.filter(b=>!b.Merged);
 const pushed=rest.filter(b=>b.Unpushed===0).length,unpushed=rest.filter(b=>!!b.Unpushed).length,unknown=rest.filter(b=>b.Unpushed===null).length;
 return branches.length+(branches.length===1?' branch: ':' branches: ')+merged+' merged, '+pushed+' pushed, '+unpushed+' unpushed'+(unknown?', '+unknown+' could not be counted':'');
}
function ScanOff({hosts}:{hosts?:string[]|null}){return hosts?.length?<section className="panel setting" role="alert"><h2>Repository scanning is off</h2><p>Off on {hosts.join(', ')}. On that machine, as the account that runs the sessions: <code>harnessdoctor repositories on</code></p></section>:null}
const idLink=repositoryURL;
const prUrl=(slug:string,n:number)=>'https://github.com/'+slug+'/pull/'+n;

export function useRepositories(initial:RepositoryBoard){
 const [board,setBoard]=useState<RepositoryBoard|null>(initial),[offline,setOffline]=useState(false);
 // The request for a newer board waits at the server, so a change shows as it arrives.
 useEffect(()=>{const c=new AbortController();let timer:ReturnType<typeof setTimeout>,version=0;
 async function refresh(){let pause=1000;try{const r=await fetch('/api/repositories'+(version?'?after='+version:''),{signal:c.signal,cache:'no-store'});if(!r.ok)throw Error();const data:RepositoryBoard=await r.json();version=data.Version||0;if(!version)pause=10000;if(!c.signal.aborted){setBoard(data);setOffline(false)}}catch{pause=5000;version=0;if(!c.signal.aborted)setOffline(true)}finally{if(!c.signal.aborted)timer=setTimeout(refresh,pause)}}
 void refresh();return()=>{c.abort();clearTimeout(timer)}},[]);
 return {board,offline};
}
type Shown=(id:string)=>string;
export type Seated={ID:string;CLI:string;Host:string;Usage?:{Model?:string}};
const where=(t:Tree)=>[t.Path||'path not sent',t.Host].filter(Boolean).join(' · ');
// Who is in which worktree, as far as the collector can see it.
function SeatTrees({repo,seats,shown}:{repo:Repo;seats:Seated[];shown:Shown}){
 const trees=repo.Trees||[],used=trees.filter(t=>t.Sessions?.length),free=trees.filter(t=>!t.Sessions?.length);
 const facts=(t:Tree)=><><div><GitBranch size={15}/><a href={treeURL(repo.ID,t.ID)}>{t.Branch||'Detached HEAD'}</a></div><span>{where(t)}</span><span>{cleanState(t)}</span><span><code>{short(t.Commit.SHA)||'—'}</code> {when(t.Commit.At)}</span></>;
 return <section className="panel setting"><div className="repohead"><h2>Seats and worktrees</h2><small>≈ {repo.ObservedTips} distinct checkout commits observed today (UTC)</small></div><p>Observed from each session's tmux directory, or the checkout set for it, and <code>git worktree list</code>. The account running it, since when, and who worked there before are not recorded. A machine sends paths once <code>harnessdoctor repositories on</code> has been run there.</p>
 {used.length?<details><summary>{used.length} worktree{used.length===1?'':'s'} with a session</summary>{used.flatMap(t=>t.Sessions!.map(id=>{const s=seats.find(x=>x.ID===id);return <div className="workrow" key={t.ID+' '+id}><div><a href={sessionURL(id)}>{shown(id)} <ArrowUpRight size={12}/></a><small>{s?.CLI||'harness unknown'} · {s?.Usage?.Model||'model not recorded'}</small></div>{facts(t)}</div>}))}</details>:<p>No session is in any of these worktrees.</p>}
 {repo.Truncated&&<p role="note">Lists were cut to fit; worktrees with a session are kept longest.</p>}
 {!!free.length&&<details><summary>{free.length} worktree{free.length===1?'':'s'} with no session</summary>{free.map(t=><div className="workrow" key={t.ID}><div>No live session</div>{facts(t)}</div>)}</details>}</section>;
}
export function SessionRepo({board,session,demo,shown}:{board:RepositoryBoard|null;session:string;demo:boolean;shown:Shown}){
 const repo=board?.Repos?.find(r=>r.Trees?.some(t=>t.Sessions?.includes(session)));
 const tree=repo?.Trees?.find(t=>t.Sessions?.includes(session));
 if(!repo||!tree)return <section className="panel setting"><h2>Repository activity</h2><p>{board?.At?'No checkout identified for this session.':'Waiting for a repository observation.'}</p></section>;
 const pr=repo.Remote?.BranchPR[tree.RemoteBranch];
 const fileState=(t:Tree)=>t.Dirty===null?'File status not checked':(t.Dirty===0?'Clean checkout':t.Dirty+' changed paths')+(t.CheckedAt?' · checked '+when(t.CheckedAt):'');
 return <section className="panel setting"><div className="repohead"><h2>Current checkout</h2><a href={idLink(repo.ID)}>{repo.Name} <ArrowUpRight size={15}/></a></div>{(tree.Sessions?.length||0)>1&&<p>Shared checkout · {tree.Sessions?.map(shown).join(", ")}</p>}<div className="branchline"><GitBranch size={17}/><a href={treeURL(repo.ID,tree.ID)}>{tree.Branch||'Detached HEAD'}</a><span>{fileState(tree)}</span></div>{!!tree.Dirty&&<div className="change-kinds" aria-label="Changed paths by category">{Object.entries(tree.Changes||{}).filter(([,n])=>n>0).map(([k,n])=><span key={k}>{k} <b>{n}</b></span>)}</div>}<div className="repo-facts"><div><small>Checkout commit</small><code>{short(tree.Commit.SHA)||'—'}</code><span>{when(tree.Commit.At)}</span></div><div><small>Open PR for {tree.RemoteBranch||"this branch"}</small>{pr?<PRLink repo={repo} pr={pr} demo={demo}/>:<strong>{repo.Remote?'None observed':'Unknown'}</strong>}<span>{repo.GitHubStatus}</span></div></div></section>;
}
function PRLink({repo,pr,demo}:{repo:Repo;pr:PR;demo:boolean}){return demo?<strong>#{pr.Number} · {pr.State.toLowerCase()}</strong>:<a href={prUrl(repo.Slug,pr.Number)} target="_blank" rel="noreferrer">#{pr.Number} · {pr.State.toLowerCase()} <ArrowUpRight size={13}/></a>}
type OwnerPR={Number:number;Title:string;Draft:boolean;Checks:string};
type OwnerRepo={Name:string;Archived:boolean;Fork:boolean;Private:boolean;Checks:string;Open:number;PRs:OwnerPR[]|null;MergedNumber:number;MergedAt:string;Old:number;Quiet:number;More:boolean;AgeUnknown:boolean;OldSince:string};
type OwnerListing={Name:string;Status:string;At:number;Repos:OwnerRepo[]|null;Old:number;Quiet:number;Partial:boolean;OldSince:string};
// Whole days from a moment to the time the listing was read.
const ageDays=(o:OwnerListing,since:string)=>Math.floor((o.At-Date.parse(since)/1000)/86400);
// Every repository of the configured owners, checked out anywhere or not.
function OwnerRepositories(){
 const [owners,setOwners]=useState<OwnerListing[]>([]);
 useEffect(()=>{const c=new AbortController();let timer:ReturnType<typeof setTimeout>;
  async function refresh(){try{const r=await fetch('/api/github',{signal:c.signal,cache:'no-store'});if(!r.ok)throw Error();const data:OwnerListing[]=await r.json();if(!c.signal.aborted)setOwners(data)}catch{}finally{if(!c.signal.aborted)timer=setTimeout(refresh,60000)}}
  void refresh();return()=>{c.abort();clearTimeout(timer)}},[]);
 const row=(o:OwnerListing)=>(r:OwnerRepo)=><p key={r.Name}><a href={'https://github.com/'+r.Name} target="_blank" rel="noreferrer">{r.Name}</a>{r.Private?' · private':''}{r.Fork?' · fork':''}{r.Archived?' · archived':''} · checks {r.Checks||'—'} · {r.Open} open{r.AgeUnknown?' · age unknown':r.Old||r.Quiet||r.More?' · '+r.Old+(r.More?'+':'')+' older than 48 h'+(r.Old?', oldest '+ageDays(o,r.OldSince)+' d':'')+' · '+r.Quiet+(r.More?'+':'')+' quiet':''}{r.MergedNumber?' · last merge #'+r.MergedNumber+' '+r.MergedAt.slice(0,10):''}{r.PRs?.map(p=><span key={p.Number}><br/>#{p.Number} {p.Title}{p.Draft?' (draft)':''} · checks {p.Checks||'—'}</span>)}</p>;
 return <>{owners.map(o=>{const all=o.Repos||[],active=all.filter(r=>!r.Fork&&!r.Archived),rest=all.filter(r=>r.Fork||r.Archived);return <section className="panel setting" key={o.Name}><div className="repohead"><h2>{o.Name} on GitHub</h2><small>{o.Status}{o.At?' · '+when(o.At):''}</small></div>{!!o.At&&<p>{o.Partial?'At least ':''}{o.Old} open pull requests older than 48 hours{o.Old?', the oldest '+ageDays(o,o.OldSince)+' days':''}; {o.Quiet} with no update for 48 hours. Archived repositories are not counted.</p>}{active.map(row(o))}{!!rest.length&&<details><summary>{rest.length} forks and archived</summary>{rest.map(row(o))}</details>}</section>})}</>;
}

export function Repositories({board,id,demo,offline,shown,seats}:{board:RepositoryBoard|null;id:string;demo:boolean;offline:boolean;shown:Shown;seats:Seated[]}){
 const repos=board?.Repos||[];const r=repos.find(x=>x.ID===id);const remote=r?.Remote;
 return <>{id&&<a className="back" href="/repositories"><ArrowLeft size={15}/> Repositories</a>}<h1>{id?(r?.Name||'Repository'): 'Repositories'}</h1>
 <p className="repo-note">{offline?'Connection interrupted · ':''}{board?.At?'Last inventory '+when(board.At):'Loading…'}</p>{board?.Incomplete&&<p role="status">Inventory is incomplete; some repositories may be stale or missing.</p>}
 <ScanOff hosts={board?.Off}/>
 {id?r?<><section className="repo-metrics">{[['Local worktrees',r.Trees?.length??0,'This monitor'],['Remote worktrees',r.PeerWorktrees??'—',r.PeerCoverage],['Remote branches',remote?.Branches??'—','GitHub branch refs'],['Open PRs',remote?.Open??'—',remote?remote.Total+' lifetime · '+remote.Merged+' merged':r.GitHubStatus]].map(([label,value,caption])=><div key={label}><small>{label}</small><strong>{value}</strong><span>{caption}</span></div>)}</section>
 <section className="panel setting"><div className="repohead"><h2>GitHub activity</h2><small>{r.GitHubStatus}{remote?' · '+when(remote.At):''}</small></div><div className="repo-facts"><div><small>Most recently opened PR</small>{remote?.Latest?<><PRLink repo={r} pr={remote.Latest} demo={demo}/><span>{date(remote.Latest.CreatedAt)}</span></>:<strong>{remote?'No pull requests':'Unknown'}</strong>}</div><div><small>Latest default-branch commit</small>{!demo&&remote?.Commit.SHA?<a href={'https://github.com/'+r.Slug+'/commit/'+remote.Commit.SHA} target="_blank" rel="noreferrer">{short(remote.Commit.SHA)} <ArrowUpRight size={13}/></a>:<code>{short(remote?.Commit.SHA||'')||'—'}</code>}<span>{remote?.DefaultBranch} {when(remote?.Commit.At||0)}</span></div><div><small>Time to merge · estimated</small><strong>{remote?.Sample?remote.MedianHours.toFixed(1)+' h median':'—'}</strong><span>{remote?.Sample?'P90 '+remote.P90Hours.toFixed(1)+' h · '+remote.Sample+' sampled PRs':'No merged PR sample'}</span></div></div></section>
 <SeatTrees repo={r} seats={seats} shown={shown}/>
 {!!r.Branches?.length&&<section className="panel setting"><div className="repohead"><h2>Local branches</h2><small>{r.ScannedAt?'Read '+when(r.ScannedAt):''}</small></div><p>{r.Summary?r.Summary.Branches+' branches: '+r.Summary.Merged+' merged and not deleted, '+r.Summary.Pushed+' pushed, '+r.Summary.Unpushed+' unpushed'+(r.Summary.Uncounted?', '+r.Summary.Uncounted+' could not be counted':''):totals(r.Branches)}. Merged means contained in {r.Base||'upstream main (none found)'}; all of it is as of the last fetch.</p><details><summary>{r.Branches.length} branch{r.Branches.length===1?'':'es'} listed</summary>{r.Truncated&&<p role="note">This list was cut to fit, keeping unpushed work first.{r.Summary?' The totals were counted before the cut.':' The totals cover only what is shown.'}</p>}{r.Branches.map(b=><div className="branchrow" key={b.Name}><div><GitBranch size={15}/>{b.Name}</div><span>{branchState(b)}</span></div>)}</details></section>}
 <p className="repo-note">To check whether a worktree is clean, run <code>harnessdoctor repositories check</code> inside it.</p>
 <section className="panel setting"><h2>Observed changes</h2>{(board?.History||[]).filter(h=>h.RepoID===r.ID).reverse().map((h,i)=><div className="change" key={i}><time>{when(h.At)}</time>{h.Detail}</div>)}</section></>:<p>Repository is outside the current inventory.</p>:<>
 {repos.length?<RepositoryTable board={board!} shown={shown}/>:board?.At?<section className="panel setting"><h2>No repositories observed</h2><p>{board.Pending?board.Pending+' found and not yet read.':'Start a session inside a Git checkout, or set a chart or repository roots in the inventory.'}</p>{!!board.WalkCut?.length&&<p role="status">The folder search did not complete in {board.WalkCut.join(', ')}; repositories may be missing.</p>}</section>:null}
 <OwnerRepositories/>
</>}</>;
}

export function Worktree({board,id,treeID,demo,shown}:{board:RepositoryBoard|null;id:string;treeID:string;demo:boolean;shown:Shown}){
 const r=board?.Repos?.find(x=>x.ID===id),t=r?.Trees?.find(x=>x.ID===treeID);
 if(!r||!t)return <p>This worktree is outside the latest inventory.</p>;
 const pr=r.Remote?.BranchPR[t.RemoteBranch];
 return <><a className="back" href={repositoryURL(r.ID)}><ArrowLeft size={15}/>{r.Name}</a><h1>{t.Branch||'Detached HEAD'}</h1>
 <section className="panel setting"><h2>Worktree activity</h2><div className="repo-facts">
 <div><small>Worktree</small><code>{t.Path||'Path not sent'}</code><span>{t.Host}</span></div>
 <div><small>Working tree</small><strong>{cleanState(t)}</strong></div>
 <div><small>Checkout commit</small><code>{short(t.Commit.SHA)||'—'}</code><span>{when(t.Commit.At)}</span></div>
 <div><small>Open pull request</small>{pr?<PRLink repo={r} pr={pr} demo={demo}/>:<strong>{r.Remote?'None observed':'Unknown'}</strong>}</div></div>
 <div className="change-kinds">{Object.entries(t.Changes||{}).filter(([,v])=>v>0).map(([k,v])=><span key={k}>{k} <b>{v}</b></span>)}</div></section>
 <section className="panel setting"><h2>Linked sessions</h2>{t.Sessions?.length?t.Sessions.map(s=><p key={s}><a href={sessionURL(s)}>{shown(s)} ↗</a></p>):<p>No linked sessions.</p>}</section></>;
}
