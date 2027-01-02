'use client';
import {Search} from 'lucide-react';
import {Fragment,useEffect,useState} from 'react';
import {repositoryURL,sessionURL} from './urls';
import {countTotal,pullsURL} from './figures';
import type {Remote,Repo,RepositoryBoard} from './repositories';

const failed:Record<string,string>={timeout:'Git did not finish in time','git-error':'Git could not read it'};

// Ages are whole minutes, hours or days at the time the board was made.
const age=(at:number,since:number)=>{if(!since||!at)return '';const s=Math.max(0,at-since);return s<3600?Math.floor(s/60)+' min':s<172800?Math.floor(s/3600)+' h':Math.floor(s/86400)+' d'};

const scannedAgo=(at:number,since:number)=>!since||!at?'':at-since<60?'just now':age(at,since)+' ago';

// Every cell holds one value. A row is one repository. A figure nobody has
// reported leaves its cell empty: unknown is not zero, and not a dash.
type Counts='unpushed'|'branches'|'merged'|'copies'|'worktrees'|'idle';
type Remotes='onGitHub'|'open';
type Times='oldest'|'pushed'|'mergedAt'|'scanned';
type Values={[k in Counts|Remotes]:number|null}&{[k in Times]:number};
type Row=Values&{pulls?:string;why?:string;hosted:boolean;key:string;name:string;href?:string;harnesses:number;now:string[];before:string[];hosts:string[];notes:string[];words:string[]};
const countKeys:Counts[]=['unpushed','branches','merged','copies','worktrees','idle'];
const openSince=(m:Remote)=>m.OldestOpen?Date.parse(m.OldestOpen.CreatedAt)/1000:0;
const plural=(n:number,one:string,many:string)=>n+' '+(n===1?one:many);
// A scan older than this is marked, so that old figures are not read as current.
const oldAfter=3600;

function local(r:Repo|undefined):{[k in Counts]:number|null}{
 const s=r?.Summary;
 return {unpushed:s?s.Unpushed:null,branches:s?s.Branches:null,merged:s?s.Merged:null,copies:s?s.Copies||0:null,worktrees:s?s.Worktrees:null,idle:s?s.Idle||0:null};
}
function github(m:Remote|undefined):{[k in Remotes]:number|null}&{oldest:number;pushed:number;mergedAt:number}{
 return {onGitHub:m?m.Branches:null,open:m?m.Open:null,oldest:m?openSince(m):0,pushed:m?.PushedAt||0,mergedAt:m?.LastMerge||0};
}
function warnings(r:Repo,at:number):string[]{
 const s=r.Summary,out:string[]=[];
 if(r.Retired)out.push(r.Retired==='none'?'Retired':'Retired, replaced by '+r.Retired);
 if(r.Failed)out.push('Scan failed: '+(failed[r.Failed]||r.Failed));
 else if(!s)out.push('Its collector has sent no counts');
 if(r.ScannedAt&&at-r.ScannedAt>oldAfter)out.push('Not read for over an hour');
 if(s?.Uncounted)out.push(plural(s.Uncounted,'branch','branches')+' not counted');
 if(s?.Shallow)out.push('Shallow clone: unpushed may be low');
 if(s?.Partial)out.push('More branches than were read');
 if(s?.Summed)out.push('Added per machine: a branch on two may count twice');
 return out;
}

// These GitHub states say nothing about one repository.
const general=['GitHub CLI unavailable','GitHub rate limit reached','Awaiting GitHub scan','not asked yet'];
const githubStatus=(r:Repo)=>r.GitHubStatus||'not asked yet';
// Why GitHub figures are missing, where that is not about one repository: a
// general state, or the one state of every repository without figures.
function missing(repos:Repo[]):string[]{
 const without=repos.filter(r=>r.Slug&&!r.Remote),states=[...new Set(without.map(githubStatus))];
 return without.length>1&&states.length===1?states:states.filter(s=>general.includes(s));
}

function repositories(repos:Repo[],at:number,shown:(id:string)=>string,overall:string[]):Row[]{
 const read=new Set(repos.map(r=>r.Slug.toLowerCase()).filter(Boolean));
 const rows:Row[]=repos.map(r=>{
  const here=[...new Set([...(r.Owners||[]),...(r.Trees||[]).flatMap(t=>t.Sessions||[])])];
  const before=(r.Worked||[]).filter(id=>!here.includes(id));
  const notes=warnings(r,at),hosts=r.Hosts||[],name=r.Slug||r.Name;
  if(r.Slug&&!r.Remote&&!overall.includes(githubStatus(r)))notes.push('GitHub: '+githubStatus(r));
  if(r.Remote){if(!r.Remote.At)notes.push('GitHub read time unknown');else if(at-r.Remote.At>3600)notes.push('GitHub read '+scannedAgo(at,r.Remote.At));if(r.GitHubStatus&&r.GitHubStatus!=='Current'&&r.GitHubStatus!=='Demo snapshot')notes.push('Latest GitHub read: '+r.GitHubStatus);}
  if(!r.Slug)notes.push(r.Failed?'Its remote has not been read':'No GitHub remote');
  return {pulls:r.GitHubStatus!=='Demo snapshot'?pullsURL(r.Slug):undefined,why:r.Slug?githubStatus(r):'No GitHub remote',hosted:!!r.Slug,key:r.ID,name,href:repositoryURL(r.ID),harnesses:here.length+before.length,now:here,before,hosts,notes,...local(r),...github(r.Remote||undefined),scanned:r.ScannedAt||0,
   words:[name,...here,...before,...here.map(shown),...before.map(shown),...hosts]};
 });
 // A repository GitHub has under another owner, with no clone here.
 for(const r of repos)for(const [owner,remote] of Object.entries(r.Forks||{})){
  const slug=owner+'/'+(r.Slug.split('/')[1]||r.Name),id=slug.toLowerCase();
  if(read.has(id))continue;
  read.add(id);
  rows.push({pulls:r.GitHubStatus!=='Demo snapshot'?pullsURL(slug):undefined,hosted:true,key:id,name:slug,harnesses:0,now:[],before:[],hosts:[],notes:['On GitHub only, no local clone',remote.At?'GitHub read '+scannedAgo(at,remote.At):'GitHub read time unknown'],...local(undefined),...github(remote),scanned:0,words:[slug]});
 }
 return rows;
}
type Key='name'|'harnesses'|Counts|Remotes|Times;
const columns:[Key,string,string][]=[
 ['name','Repository','One row for each repository, by owner and name. Open a row for the names.'],
 ['harnesses','Harnesses','Sessions that work in it or have been seen on it. One can count in several repositories.'],
 ['unpushed','Unpushed branches','Distinct local branch names with commits on no remote branch.'],
 ['branches','Local branches','Distinct branch names across clones and machines, each as its copy with the most at risk.'],
 ['merged','Merged, not deleted','Local branches merged into the base branch and still there.'],
 ['onGitHub','Branches on GitHub','Branches of the repository on GitHub.'],
 ['open','Open PRs','Open pull requests.'],
 ['oldest','Oldest open PR','Age of the oldest open pull request.'],
 ['pushed','Last push','Newest push.'],
 ['mergedAt','Last merge','Newest merged pull request.'],
 ['copies','Local copies','Clones, on every machine.'],
 ['worktrees','Worktrees','Worktrees of every clone, on every machine.'],
 ['idle','No session, commit >7d','Worktrees without a linked session whose checked-out commit is over seven days old. This does not measure worktree or repository activity.'],
 ['scanned','Last update','Age of the newest local scan of this repository.']];
const isTime=(k:Key):k is Times=>k==='oldest'||k==='pushed'||k==='mergedAt'||k==='scanned';
const isCount=(k:Key):k is Counts|Remotes=>countKeys.includes(k as Counts)||k==='onGitHub'||k==='open';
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
const cell=(l:Row,k:Key,at:number)=>k==='name'?null:k==='scanned'?scannedAgo(at,l[k]):isTime(k)?age(at,l[k]):l[k]??'';

const scopes = [
 {id:'all',name:'Repositories',kind:'all',match:(_:Row)=>true},
 {id:'active',name:'With sessions',kind:'working',match:(r:Row)=>r.now.length>0},
 {id:'unpushed',name:'With unpushed work',kind:'attention',match:(r:Row)=>r.unpushed===null?null:r.unpushed>0},
 {id:'open',name:'With open PRs',kind:'unknown',match:(r:Row)=>r.open===null?null:r.open>0}
] as const;

// `github` is why GitHub cannot be read, empty when it can. Without it the two GitHub columns would say Unknown on every row, so they are left out and one banner says why.
export function RepositoryTable({board,seats:sessions,shown,github}:{board:RepositoryBoard;seats:{ID:string}[];shown:(id:string)=>string;github?:string}){
 // The address holds what was chosen, so that it can be reloaded, bookmarked and sent to someone.
 const [address]=useState(()=>new URLSearchParams(location.search));
 const [key,setKey]=useState<Key>(columns.find(([k])=>k===address.get('sort'))?.[0]||'harnesses'),[down,setDown]=useState(address.get('dir')==='desc'||(address.get('dir')!=='asc'&&address.get('sort')!=='name')),[filter,setFilter]=useState(address.get('q')||''),[opened,setOpened]=useState(address.get('open')||''),[showUnused,setShowUnused]=useState(address.get('unused')==='1');
 const [scope,setScope]=useState<string>(scopes.find(s=>s.id===address.get('scope'))?.id??'all');
 const current=scopes.find(s=>s.id===scope)??scopes[0];
 useEffect(()=>{const url=new URL(location.href);
  for(const [name,value,base] of [['scope',scope,'all'],['q',filter,''],['sort',key,'harnesses'],['dir',down?'desc':'asc',key==='name'?'asc':'desc'],['open',opened,''],['unused',showUnused?'1':'','']]){
   if(value===base)url.searchParams.delete(name);else url.searchParams.set(name,value)
  }
  if(url.href!==location.href)history.replaceState(history.state,'',url);
 },[filter,key,down,opened,showUnused,scope]);
 const wanted=filter.trim().toLowerCase();
 // A session seen here before may be gone, and has no page then.
 const open=new Set(sessions.map(s=>s.ID));
 const repos=board.Repos||[];
 const why=missing(repos),all=repositories(repos,board.At,shown,why);
 // Keep remote counts visible even before the first successful GitHub read.
 const known=(r:Row,k:Key)=>k==='name'||k==='harnesses'||(isTime(k)?r[k]>0:r[k]!==null);
 const shownColumns=columns.filter(([k])=>k==='onGitHub'||k==='open'?!github:all.some(r=>known(r,k))||!all.length);
 // A sort on a column that is left out falls back to Harnesses.
 const sortKey:Key=shownColumns.some(([k])=>k===key)?key:'harnesses';
 // A note on every row is said once above the table.
 const common=all.length>1?all[0].notes.filter(n=>all.every(r=>r.notes.includes(n))):[];
 const rows=all.filter(r=>current.match(r)).map(r=>({...r,notes:r.notes.filter(n=>!common.includes(n))})).filter(r=>!wanted||r.words.some(v=>v.toLowerCase().includes(wanted))).sort((a,b)=>compare(a,b,sortKey,down));
 // Repositories no session works in or was seen on are folded away until asked for, unless a filter is typed.
 const unused=rows.filter(r=>r.harnesses===0),fold=scope==='all'&&!wanted&&!showUnused&&unused.length>0&&unused.length<rows.length,visible=fold?rows.filter(r=>r.harnesses>0):rows;
 const local=rows.filter(r=>r.href),counted=local.filter(r=>r.branches!==null).length;
 const hosted=rows.filter(r=>r.hosted),asked=hosted.filter(r=>r.onGitHub!==null).length;
 const choose=(k:Key)=>{if(k===sortKey)setDown(!down);else{setKey(k);setDown(k!=='name')}};
 // A total is the sum of the column; names are counted once however many rows list them.
 const total=(k:Key)=>k==='harnesses'?new Set(rows.flatMap(r=>[...r.now,...r.before])).size:isCount(k)?countTotal(rows.map(r=>r[k])):'';
 return <>
 <div className="readouts repo-scopes" role="group" aria-label="Filter by repository activity">
 {scopes.map(s=>{
  const values=all.map(s.match);
  const known=values.filter(v=>v!==null).length;
  const count=values.filter(Boolean).length;
  return <button key={s.id} data-kind={s.kind} data-scope={s.id} aria-pressed={scope===s.id} disabled={known===0&&scope!==s.id&&s.id!=='all'} onClick={()=>{setScope(scope===s.id?'all':s.id);setOpened('')}}>
    <strong>{known?count:'—'}</strong><span><i/>{s.name}</span>
    {known<all.length&&<small>{all.length-known} unknown</small>}
  </button>
 })}
 </div>
 {!!github&&<p className="repo-note" role="status">GitHub is not connected: {github} The branch and pull-request columns are hidden until it is.</p>}
 {!github&&asked>=hosted.length&&<p className="repo-note">Totals cover the repositories listed here, as of their last GitHub read.</p>}
 {!!wanted&&<p className="search-filter" role="status">Filter: <strong>{filter.trim()}</strong> · {plural(rows.length,'repository','repositories')} <button type="button" onClick={()=>setFilter('')}>Clear filter</button></p>}
 <div className="controls fleet-controls"><label className="quick-find"><Search size={15}/><input type="search" placeholder="Filter repositories" aria-label="Filter repositories" value={filter} onChange={e=>setFilter(e.target.value)} onKeyDown={e=>{if(e.key==='Escape')setFilter('')}}/><kbd>F</kbd></label><div className="phonesort"><label>Sort by <select value={sortKey} onChange={e=>choose(e.target.value as Key)}>{shownColumns.map(([k,label])=><option key={k} value={k}>{label}</option>)}</select></label><button onClick={()=>setDown(!down)}>{down?'Descending ↓':'Ascending ↑'}</button></div></div>
 {!!board.Pending&&<p className="repo-note" role="status">{board.Pending} repositories found and not yet read; totals do not include them.</p>}
 {counted<local.length&&<p className="repo-note" role="status">Local counts have arrived for {counted} of {local.length} repositories.</p>}
 {!!board.WalkCut?.length&&<p className="repo-note" role="status">The folder search stopped at its limit in {board.WalkCut.join(', ')}; repositories may be missing.</p>}
 {!github&&asked<hosted.length&&<p className="repo-note" role="status">Remote totals are incomplete. {asked?'GitHub figures cover '+asked+' of '+hosted.length+' repositories on GitHub':'No GitHub figures yet'}{why.length?': '+why.join(', '):''}.</p>}
 {!!common.length&&<p className="repo-note" role="status">Every repository: {common.join('. ')}.</p>}
 <div className="tablewrap repowrap"><table className="repotable">
 <thead><tr>{shownColumns.map(([k,label,help])=><th key={k} data-col={k} data-sorted={k===sortKey||undefined} title={help} aria-sort={k===sortKey?(down?'descending':'ascending'):'none'}><button className="colsort" onClick={()=>choose(k)}>{label}{k===sortKey?(down?' ↓':' ↑'):''}</button></th>)}<th>Notes</th></tr>
 {!!rows.length&&<tr className="totals"><th>Total of {plural(rows.length,'repository','repositories')}</th>{shownColumns.slice(1).map(([k,label])=><th key={k} data-col={k} data-sorted={k===sortKey||undefined} data-label={label}>{(k==='onGitHub'||k==='open')&&total(k)===''?'Unknown':total(k)}</th>)}<th/></tr>}</thead>
 <tbody>{visible.map(r=>{const seats=([['Works here',r.now],['Seen before',r.before]] as const).filter(([,ids])=>ids.length);return <Fragment key={r.key}><tr>
 <td><button className="expand" aria-expanded={opened===r.key} onClick={()=>setOpened(opened===r.key?'':r.key)}><strong>{r.name}</strong></button></td>{shownColumns.slice(1).map(([k,label])=><td key={k} data-col={k} data-sorted={k===sortKey||undefined} data-label={label}>{(k==='onGitHub'||k==='open')&&r[k]===null?<span title={r.why||'GitHub count unavailable'}>Unknown</span>:k==='open'&&r.pulls&&r.open!==null?<a href={r.pulls} target="_blank" rel="noreferrer" aria-label={plural(r.open,'open pull request','open pull requests')+' for '+r.name}>{r.open}</a>:cell(r,k,board.At)}</td>)}<td className="notes" data-label="Notes">{r.notes.join('. ')}</td></tr>
 {opened===r.key&&<tr className="who"><td colSpan={shownColumns.length+1}><div className="inview"><dl>{seats.map(([label,ids])=><div key={label}><dt>{label}</dt><dd>{ids.map(id=>open.has(id)?<a key={id} href={sessionURL(id)}>{shown(id)}</a>:<span key={id}>{shown(id)}</span>)}</dd></div>)}{!!r.hosts.length&&<div><dt>Hosts</dt><dd>{r.hosts.map(h=><span key={h}>{h}</span>)}</dd></div>}</dl>{!seats.length&&<p>No session has been seen on it.</p>}{r.href&&<a href={r.href}>Repository page ↗</a>}</div></td></tr>}
 </Fragment>})}{scope==='all'&&!wanted&&unused.length>0&&unused.length<rows.length&&<tr className="unused"><td colSpan={shownColumns.length+1}><button onClick={()=>setShowUnused(!showUnused)} aria-expanded={showUnused}>{showUnused?'Hide':'Show'} the {plural(unused.length,'repository','repositories')} no session works in</button></td></tr>}{!rows.length&&<tr className="nomatch"><td colSpan={shownColumns.length+1}><span>No repository matches{scope!=='all'&&<> this view <button onClick={()=>setScope('all')}>Show all</button></>}{wanted?' “'+filter.trim()+'”':''}. {!!wanted&&<button onClick={()=>setFilter('')}>Clear filter</button>}</span></td></tr>}</tbody></table></div>
 </>;
}
