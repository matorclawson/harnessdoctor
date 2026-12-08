'use client';
import {Fragment,useState} from 'react';
import {repositoryURL} from './urls';
import type {Remote,Repo,RepositoryBoard} from './repositories';

const failed:Record<string,string>={timeout:'Git did not finish in time','git-error':'Git could not read it'};
const unresolved:Record<string,string>={'no-folder':'no session is running and no chart folder is known','not-a-checkout':'its folder is not inside a Git checkout','unreadable':'reading its folder or repository did not finish'};

// Ages are whole minutes, hours or days at the time the board was made.
const age=(at:number,since:number)=>{if(!since||!at)return '—';const s=Math.max(0,at-since);return s<3600?Math.floor(s/60)+' min':s<172800?Math.floor(s/3600)+' h':Math.floor(s/86400)+' d'};

// A project is every repository of one name, whoever owns it.
type Owned={owner:string;remote:Remote};
type Row={key:string;name:string;repos:Repo[];seats:string[];hosts:string[];owned:Owned[];counted:number;copies:number;branches:number;unpushed:number;uncounted:number;merged:number;worktrees:number;idle:number;remoteBranches:number|null;open:number|null;oldest:number;pushed:number;mergedAt:number;scanned:number};
const projectName=(r:Repo)=>r.Slug?r.Slug.split('/')[1]:r.Name;
function projects(repos:Repo[]):Row[]{
 const by=new Map<string,Repo[]>();
 for(const r of repos){const k=r.Slug?projectName(r).toLowerCase():r.ID;by.set(k,[...(by.get(k)||[]),r])}
 return [...by].map(([key,list])=>{
  const owned=new Map<string,Remote>();
  for(const r of list){for(const [owner,remote] of Object.entries(r.Forks||{}))owned.set(owner,remote);if(r.Remote&&r.Slug)owned.set(r.Slug.split('/')[0],r.Remote)}
  const all=[...owned].map(([owner,remote])=>({owner,remote})).sort((a,b)=>a.owner.localeCompare(b.owner));
  const total=(f:(r:Repo)=>number|undefined)=>list.reduce((n,r)=>n+(f(r)||0),0);
  const oldest=all.map(o=>o.remote.OldestOpen?Date.parse(o.remote.OldestOpen.CreatedAt)/1000:0).filter(Boolean);
  return {key,name:projectName(list[0]),repos:list,seats:[...new Set(list.flatMap(r=>r.Owners||[]))].sort(),hosts:[...new Set(list.flatMap(r=>r.Hosts||[]))].sort(),owned:all,
   counted:list.filter(r=>r.Summary).length,copies:total(r=>r.Summary?.Copies),branches:total(r=>r.Summary?.Branches),unpushed:total(r=>r.Summary?.Unpushed),uncounted:total(r=>r.Summary?.Uncounted),merged:total(r=>r.Summary?.Merged),worktrees:total(r=>r.Summary?.Worktrees),idle:total(r=>r.Summary?.Idle),
   remoteBranches:all.length?all.reduce((n,o)=>n+o.remote.Branches,0):null,open:all.length?all.reduce((n,o)=>n+o.remote.Open,0):null,oldest:oldest.length?Math.min(...oldest):0,
   pushed:Math.max(0,...all.map(o=>o.remote.PushedAt||0)),mergedAt:Math.max(0,...all.map(o=>o.remote.LastMerge||0)),scanned:Math.max(0,...list.map(r=>r.ScannedAt||0))};
 });
}
type Key='name'|'seats'|'remoteBranches'|'open'|'pushed'|'mergedAt'|'copies'|'branches'|'unpushed'|'merged'|'worktrees'|'idle'|'scanned';
const columns:[Key,string][]=[['name','Project'],['seats','Seats'],['unpushed','Unpushed branches'],['branches','Local branches'],['merged','Merged, not deleted'],['remoteBranches','Remote branches'],['open','Open PRs (oldest)'],['pushed','Last push'],['mergedAt','Last merge'],['copies','Local copies'],['worktrees','Worktrees'],['idle','Idle over 7 d'],['scanned','Scanned']];
const branchUnit='Distinct branch names in each repository, across clones and machines, each as its copy with the most at risk. A project row adds its repositories, such as an upstream and a fork.';
const help:Partial<Record<Key,string>>={unpushed:branchUnit+' Commits on no remote branch.',branches:branchUnit,merged:branchUnit+' Merged into the base branch and still there.',copies:'Clones, on every machine.',worktrees:'Worktrees of every clone, on every machine.'};
// An unknown value sorts last whichever way the column runs.
function compare(a:Row,b:Row,key:Key,down:boolean){
 const value=(r:Row)=>key==='name'?r.name.toLowerCase():key==='seats'?r.seats.join(' '):key==='pushed'||key==='mergedAt'||key==='scanned'?r[key]||null:key==='remoteBranches'||key==='open'?r[key]:r.counted?r[key]:null;
 const x=value(a),y=value(b);
 if(x===y)return a.name.localeCompare(b.name);
 if(x===null||x==='')return 1;
 if(y===null||y==='')return -1;
 return (x<y?-1:1)*(down?-1:1);
}
type Sum='branches'|'unpushed'|'merged'|'copies'|'worktrees'|'idle';
const sum=(rows:Row[],key:Sum)=>rows.reduce((n,r)=>n+r[key],0);

export function RepositoryTable({board,shown}:{board:RepositoryBoard;shown:(id:string)=>string}){
 const [key,setKey]=useState<Key>('unpushed'),[down,setDown]=useState(true),[filter,setFilter]=useState(''),[opened,setOpened]=useState('');
 const wanted=filter.trim().toLowerCase();
 const rows=projects(board.Repos||[]).filter(r=>!wanted||[r.name,...r.seats,...r.hosts,...r.owned.map(o=>o.owner),...r.repos.map(x=>x.Name)].some(v=>v.toLowerCase().includes(wanted))).sort((a,b)=>compare(a,b,key,down));
 const complete=rows.filter(r=>r.repos.every(x=>x.Summary&&!x.Failed&&!x.Summary.Partial&&!x.Summary.Shallow&&!x.Summary.Uncounted&&!x.Summary.Summed)).length,onGitHub=rows.filter(r=>r.repos.some(x=>x.Slug)),asked=onGitHub.filter(r=>r.owned.length).length;
 const uncounted=rows.reduce((n,r)=>n+r.uncounted,0);
 // Seats with no repository are a row of the table, above the projects, whatever the order.
 const lost=(board.Unmapped||[]).filter(id=>!wanted||shown(id).toLowerCase().includes(wanted));
 const choose=(k:Key)=>{if(k===key)setDown(!down);else{setKey(k);setDown(k!=='name'&&k!=='seats')}};
 const local=(r:Row,v:number)=>r.counted?v:'—';
 const perOwner=(r:Row,f:(o:Owned)=>string)=>r.owned.length?r.owned.map(o=><span className="owned" key={o.owner}><small>{o.owner}</small> {f(o)}</span>):<small>{r.repos.find(x=>x.Slug)?.GitHubStatus||'No GitHub origin'}</small>;
 return <>
 <div className="controls"><label className="search"><input aria-label="Filter projects" placeholder="Filter by project, owner, seat or host" value={filter} onChange={e=>setFilter(e.target.value)}/></label></div>
 {!!board.Pending&&<p className="repo-note" role="status">{board.Pending} repositories found and not yet read; totals do not include them.</p>}
 {complete<rows.length&&<p className="repo-note" role="status">Local totals are complete for {complete} of {rows.length} projects.</p>}
 {!!board.WalkCut?.length&&<p className="repo-note" role="status">The folder search stopped at its limit in {board.WalkCut.join(', ')}; repositories may be missing.</p>}
 {asked<onGitHub.length&&<p className="repo-note" role="status">GitHub totals cover {asked} of {onGitHub.length} projects on GitHub.</p>}
 {!!uncounted&&<p className="repo-note" role="status">{uncounted} branches could not be counted and are not in Unpushed.</p>}
 <div className="tablewrap repowrap"><table className="repotable">
 <thead><tr>{columns.map(([k,label])=><th key={k} title={help[k]} aria-sort={k===key?(down?'descending':'ascending'):'none'}><button className="colsort" onClick={()=>choose(k)}>{label}{k===key?(down?' ↓':' ↑'):''}</button></th>)}</tr>
 <tr className="totals"><th>Total · {rows.length}</th><th/><th>{sum(rows,'unpushed')}</th><th>{sum(rows,'branches')}</th><th>{sum(rows,'merged')}</th><th>{asked?rows.reduce((n,r)=>n+(r.remoteBranches||0),0):'—'}</th><th>{asked?rows.reduce((n,r)=>n+(r.open||0),0):'—'}</th><th/><th/><th>{sum(rows,'copies')}</th><th>{sum(rows,'worktrees')}</th><th>{sum(rows,'idle')}</th><th/></tr></thead>
 <tbody>{!!lost.length&&<tr className="flagged"><td colSpan={columns.length}><strong>No repository · {lost.length} seat{lost.length===1?'':'s'}</strong><ul>{lost.map(id=><li key={id}>{shown(id)}: {unresolved[board.Why?.[id]||'']||'reason not reported by its collector'}</li>)}</ul></td></tr>}{rows.map(r=><Fragment key={r.key}><tr>
 <td><button className="expand" aria-expanded={opened===r.key} onClick={()=>setOpened(opened===r.key?'':r.key)}><strong>{r.name}</strong></button>{r.repos.some(x=>x.Retired)&&<small role="note">Retired{(()=>{const to=r.repos.find(x=>x.Retired)!.Retired;return to==='none'?'':', replaced by '+to})()}</small>}{r.repos.some(x=>x.Failed)&&<small role="note">Scan failed: {r.repos.filter(x=>x.Failed).map(x=>failed[x.Failed!]||x.Failed).join(', ')}</small>}{r.repos.some(x=>x.Summary?.Shallow)&&<small role="note">Shallow clone: unpushed may be low</small>}{r.repos.some(x=>x.Summary?.Partial)&&<small role="note">More branches than were read</small>}{r.repos.some(x=>x.Summary?.Summed)&&<small role="note">Added per machine: a branch on two may count twice</small>}</td>
 <td title={r.seats.join(', ')}>{r.seats[0]||'—'}{r.seats.length>1?' +'+(r.seats.length-1):''}{!!r.hosts.length&&<small>{r.hosts.join(', ')}</small>}</td>
 <td>{local(r,r.unpushed)}{!!r.uncounted&&<small>{r.uncounted} not counted</small>}</td><td>{local(r,r.branches)}</td><td>{local(r,r.merged)}</td>
 <td>{perOwner(r,o=>String(o.remote.Branches))}</td>
 <td>{perOwner(r,o=>o.remote.Open+(o.remote.OldestOpen?' ('+age(board.At,Date.parse(o.remote.OldestOpen.CreatedAt)/1000)+')':''))}</td>
 <td>{age(board.At,r.pushed)}</td><td>{age(board.At,r.mergedAt)}</td><td>{local(r,r.copies)}</td><td>{local(r,r.worktrees)}</td><td>{local(r,r.idle)}</td><td>{age(board.At,r.scanned)}</td></tr>
 {opened===r.key&&r.repos.map(x=><tr className="member" key={x.ID}><td><a href={repositoryURL(x.ID)}>{x.Name} ↗</a></td><td>{(x.Owners||[]).join(', ')||'—'}</td><td>{x.Summary?x.Summary.Unpushed:'—'}</td><td>{x.Summary?x.Summary.Branches:'—'}</td><td>{x.Summary?x.Summary.Merged:'—'}</td><td>{x.Remote?x.Remote.Branches:'—'}</td><td>{x.Remote?x.Remote.Open:'—'}</td><td>{age(board.At,x.Remote?.PushedAt||0)}</td><td>{age(board.At,x.Remote?.LastMerge||0)}</td><td>{x.Summary?.Copies??'—'}</td><td>{x.Summary?x.Summary.Worktrees:'—'}</td><td>{x.Summary?x.Summary.Idle||0:'—'}</td><td>{age(board.At,x.ScannedAt||0)}</td></tr>)}
 </Fragment>)}</tbody></table></div>
 {!rows.length&&<p className="repo-note">No project matches.</p>}
 </>;
}
