'use client';
import {Fragment,useState} from 'react';
import {repositoryURL} from './urls';
import type {Remote,Repo,RepositoryBoard} from './repositories';

const failed:Record<string,string>={timeout:'Git did not finish in time','git-error':'Git could not read it'};
const unresolved:Record<string,string>={'no-folder':'no session is running and no chart folder is known','not-a-checkout':'its folder is not inside a Git checkout','unreadable':'reading its folder or repository did not finish'};

// Ages are whole minutes, hours or days at the time the board was made.
const age=(at:number,since:number)=>{if(!since||!at)return '—';const s=Math.max(0,at-since);return s<3600?Math.floor(s/60)+' min':s<172800?Math.floor(s/3600)+' h':Math.floor(s/86400)+' d'};

const scannedAgo=(at:number,since:number)=>!since||!at?'—':at-since<60?'just now':age(at,since)+' ago';

// Every cell holds one value. A row is a project, or under it one repository.
type Counts='unpushed'|'branches'|'merged'|'copies'|'worktrees'|'idle';
type Remotes='onGitHub'|'onForks'|'open';
type Times='oldest'|'pushed'|'mergedAt'|'scanned';
type Values={[k in Counts|Remotes]:number|null}&{[k in Times]:number};
type Line=Values&{key:string;name:string;href?:string;seats:number;notes:string[];who?:string};
type Row=Line&{members:Line[];words:string[]};
const countKeys:Counts[]=['unpushed','branches','merged','copies','worktrees','idle'];
const projectName=(r:Repo)=>r.Slug?r.Slug.split('/')[1]:r.Name;
const openSince=(m:Remote)=>m.OldestOpen?Date.parse(m.OldestOpen.CreatedAt)/1000:0;
const plural=(n:number,one:string,many:string)=>n+' '+(n===1?one:many);

function local(r:Repo|undefined):{[k in Counts]:number|null}{
 const s=r?.Summary;
 return {unpushed:s?s.Unpushed:null,branches:s?s.Branches:null,merged:s?s.Merged:null,copies:s?s.Copies||0:null,worktrees:s?s.Worktrees:null,idle:s?s.Idle||0:null};
}
// A GitHub repository counts in one of two columns: the project's main
// repository, or a fork of it (the same project under another owner).
function github(m:Remote|undefined,main:boolean):{[k in Remotes]:number|null}&{oldest:number;pushed:number;mergedAt:number}{
 return {onGitHub:m&&main?m.Branches:null,onForks:m&&!main?m.Branches:null,open:m?m.Open:null,oldest:m?openSince(m):0,pushed:m?.PushedAt||0,mergedAt:m?.LastMerge||0};
}
function warnings(r:Repo):string[]{
 const s=r.Summary,out:string[]=[];
 if(r.Retired)out.push(r.Retired==='none'?'Retired':'Retired, replaced by '+r.Retired);
 if(r.Failed)out.push('Scan failed: '+(failed[r.Failed]||r.Failed));
 if(s?.Uncounted)out.push(plural(s.Uncounted,'branch','branches')+' not counted');
 if(s?.Shallow)out.push('Shallow clone: unpushed may be low');
 if(s?.Partial)out.push('More branches than were read');
 if(s?.Summed)out.push('Added per machine: a branch on two may count twice');
 return out;
}
const sumOf=(lines:Line[],k:Counts|Remotes)=>lines.some(l=>l[k]!==null)?lines.reduce((n,l)=>n+(l[k]||0),0):null;
const newest=(lines:Line[],k:Times)=>Math.max(0,...lines.map(l=>l[k]));

// A project is every repository of one name, whoever owns it. Its main
// repository is the one with the most local clones here.
function projects(repos:Repo[],at:number,shown:(id:string)=>string):Row[]{
 const by=new Map<string,Repo[]>();
 for(const r of repos){const k=r.Slug?projectName(r).toLowerCase():r.ID;by.set(k,[...(by.get(k)||[]),r])}
 return [...by].map(([key,list])=>{
  const ordered=[...list].sort((a,b)=>(b.Summary?.Copies||0)-(a.Summary?.Copies||0)||a.ID.localeCompare(b.ID));
  const main=ordered.find(r=>r.Slug)?.Slug.toLowerCase();
  const remotes=new Map<string,{slug:string;remote:Remote}>();
  for(const r of ordered)for(const [owner,remote] of Object.entries(r.Forks||{})){const slug=owner+'/'+projectName(r);remotes.set(slug.toLowerCase(),{slug,remote})}
  for(const r of ordered)if(r.Slug&&r.Remote)remotes.set(r.Slug.toLowerCase(),{slug:r.Slug,remote:r.Remote});
  const members:Line[]=ordered.map(r=>{
   const mine=r.Slug.toLowerCase(),found=r.Slug?remotes.get(mine):undefined;
   const seats=r.Owners||[],notes=warnings(r);
   if(r.Slug&&!found)notes.push('GitHub: '+(r.GitHubStatus||'not asked yet'));
   if(!r.Slug)notes.push('No GitHub origin');
   // Who is there goes on a line of its own, the width of the table.
   const who=[seats.length?'Seats: '+seats.map(shown).join(', '):'',r.Hosts?.length?'On '+r.Hosts.join(', '):''].filter(Boolean).join('. ');
   return {key:r.ID,name:r.Slug||r.Name,href:repositoryURL(r.ID),seats:seats.length,notes,who,...local(r),...github(found?.remote,mine===main),scanned:r.ScannedAt||0};
  });
  const read=new Set(ordered.map(r=>r.Slug.toLowerCase()));
  for(const [id,{slug,remote}] of remotes)if(!read.has(id))members.push({key:id,name:slug,seats:0,notes:['On GitHub only, no local clone'],...local(undefined),...github(remote,id===main),scanned:0});
  const seats=[...new Set(list.flatMap(r=>r.Owners||[]))];
  const notes=[...new Set(list.flatMap(warnings))];
  if(main&&!remotes.size)notes.push('GitHub: '+(list.find(r=>r.Slug)?.GitHubStatus||'not asked yet'));
  if(!main)notes.push('No GitHub origin');
  const totals=Object.fromEntries([...countKeys,'onGitHub','onForks','open'].map(k=>[k,sumOf(members,k as Counts|Remotes)])) as {[k in Counts|Remotes]:number|null};
  // A main repository that answered has no forks counted as none, not unknown.
  if(totals.onForks===null&&totals.onGitHub!==null)totals.onForks=0;
  const open=members.map(m=>m.oldest).filter(Boolean);
  return {key,name:projectName(ordered[0]),seats:seats.length,notes,members,...totals,oldest:open.length?Math.min(...open):0,pushed:newest(members,'pushed'),mergedAt:newest(members,'mergedAt'),scanned:newest(members,'scanned'),
   words:[projectName(ordered[0]),...seats,...seats.map(shown),...list.flatMap(r=>r.Hosts||[]),...members.map(m=>m.name)]};
 });
}
type Key='name'|'seats'|Counts|Remotes|Times;
const columns:[Key,string,string][]=[
 ['name','Project','Every repository of one name, whoever owns it. Open a row to see each by its full name.'],
 ['seats','Seats','Seats whose session or chart folder is in it. Open the row for their names.'],
 ['unpushed','Unpushed branches','Distinct local branch names with commits on no remote branch.'],
 ['branches','Local branches','Distinct branch names in each repository, across clones and machines, each as its copy with the most at risk.'],
 ['merged','Merged,\u00a0not deleted','Local branches merged into the base branch and still there.'],
 ['onGitHub','Branches on\u00a0GitHub','Branches of the main repository, the one with the most local clones.'],
 ['onForks','Branches on\u00a0forks','Branches of the same project under other owners, added. A branch on both counts in both columns.'],
 ['open','Open\u00a0PRs','Open pull requests of the main repository and of its forks, added.'],
 ['oldest','Oldest open\u00a0PR','Age of the oldest open pull request of any of them.'],
 ['pushed','Last push','Newest push to any of them.'],
 ['mergedAt','Last merge','Newest merged pull request in any of them.'],
 ['copies','Local copies','Clones, on every machine.'],
 ['worktrees','Worktrees','Worktrees of every clone, on every machine.'],
 ['idle','Idle 7+ days','Worktrees with no session whose commit is over seven days old.'],
 ['scanned','Scanned','Age of the newest local scan.']];
const isTime=(k:Key):k is Times=>k==='oldest'||k==='pushed'||k==='mergedAt'||k==='scanned';
// An unknown value sorts last whichever way the column runs.
function compare(a:Row,b:Row,key:Key,down:boolean){
 // The oldest pull request sorts by its age, the other times by their date.
 const value=(r:Row)=>key==='name'?r.name.toLowerCase():key==='oldest'?(r.oldest?-r.oldest:null):isTime(key)?r[key]||null:r[key];
 const x=value(a),y=value(b);
 if(x===y)return a.name.localeCompare(b.name);
 if(x===null)return 1;
 if(y===null)return -1;
 return (x<y?-1:1)*(down?-1:1);
}
const cell=(l:Line,k:Key,at:number)=>k==='name'?null:k==='scanned'?scannedAgo(at,l[k]):isTime(k)?age(at,l[k]):l[k]??'—';

export function RepositoryTable({board,shown}:{board:RepositoryBoard;shown:(id:string)=>string}){
 const [key,setKey]=useState<Key>('unpushed'),[down,setDown]=useState(true),[filter,setFilter]=useState(''),[opened,setOpened]=useState('');
 const wanted=filter.trim().toLowerCase();
 const all=projects(board.Repos||[],board.At,shown);
 const rows=all.filter(r=>!wanted||r.words.some(v=>v.toLowerCase().includes(wanted))).sort((a,b)=>compare(a,b,key,down));
 const repos=board.Repos||[];
 const complete=rows.filter(r=>repos.filter(x=>(x.Slug?projectName(x).toLowerCase():x.ID)===r.key).every(x=>x.Summary&&!x.Failed&&!x.Summary.Partial&&!x.Summary.Shallow&&!x.Summary.Uncounted&&!x.Summary.Summed)).length;
 const hosted=rows.filter(r=>r.members.some(m=>!m.notes.includes('No GitHub origin'))),asked=hosted.filter(r=>r.onGitHub!==null||r.onForks!==null).length;
 // Seats with no repository are a row of the table, above the projects, whatever the order.
 const lost=(board.Unmapped||[]).filter(id=>!wanted||shown(id).toLowerCase().includes(wanted));
 const choose=(k:Key)=>{if(k===key)setDown(!down);else{setKey(k);setDown(k!=='name')}};
 // A total is the sum of the values shown above it; times have none.
 const total=(k:Key)=>k==='name'||isTime(k)?'':k==='seats'?rows.reduce((n,r)=>n+r.seats,0):rows.some(r=>r[k]!==null)?rows.reduce((n,r)=>n+(r[k]||0),0):'—';
 const values=(l:Line)=>columns.slice(1).map(([k])=><td key={k}>{cell(l,k,board.At)}</td>);
 return <>
 <div className="controls"><label className="search"><input aria-label="Filter projects" placeholder="Filter by project, owner, seat or host" value={filter} onChange={e=>setFilter(e.target.value)}/></label></div>
 {!!board.Pending&&<p className="repo-note" role="status">{board.Pending} repositories found and not yet read; totals do not include them.</p>}
 {complete<rows.length&&<p className="repo-note" role="status">Local totals are complete for {complete} of {rows.length} projects.</p>}
 {!!board.WalkCut?.length&&<p className="repo-note" role="status">The folder search stopped at its limit in {board.WalkCut.join(', ')}; repositories may be missing.</p>}
 {asked<hosted.length&&<p className="repo-note" role="status">GitHub totals cover {asked} of {hosted.length} projects on GitHub.</p>}
 <div className="tablewrap repowrap"><table className="repotable">
 <thead><tr>{columns.map(([k,label,help])=><th key={k} title={help} aria-sort={k===key?(down?'descending':'ascending'):'none'}><button className="colsort" onClick={()=>choose(k)}>{label}{k===key?(down?' ↓':' ↑'):''}</button></th>)}<th>Notes</th></tr>
 {!!rows.length&&<tr className="totals"><th>Total of {plural(rows.length,'project','projects')}</th>{columns.slice(1).map(([k])=><th key={k}>{total(k)}</th>)}<th/></tr>}</thead>
 <tbody>{!!lost.length&&<tr className="flagged"><td colSpan={columns.length+1}><strong>No repository · {plural(lost.length,'seat','seats')}</strong><ul>{lost.map(id=><li key={id}>{shown(id)}: {unresolved[board.Why?.[id]||'']||'reason not reported by its collector'}</li>)}</ul></td></tr>}{rows.map(r=><Fragment key={r.key}><tr>
 <td><button className="expand" aria-expanded={opened===r.key} onClick={()=>setOpened(opened===r.key?'':r.key)}><strong>{r.name}</strong></button></td>{values(r)}<td className="notes">{r.notes.join('. ')}</td></tr>
 {opened===r.key&&r.members.map(m=><Fragment key={m.key}><tr className="member"><td>{m.href?<a href={m.href}>{m.name} ↗</a>:m.name}</td>{values(m)}<td className="notes">{m.notes.join('. ')}</td></tr>{!!m.who&&<tr className="who"><td colSpan={columns.length+1}>{m.who}</td></tr>}</Fragment>)}
 </Fragment>)}{!rows.length&&<tr className="nomatch"><td colSpan={columns.length+1}><span>No project matches{wanted?' “'+filter.trim()+'”':''}. {!!wanted&&<button onClick={()=>setFilter('')}>Clear filter</button>}</span></td></tr>}</tbody></table></div>
 </>;
}
