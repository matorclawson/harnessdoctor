'use client';
import {useState} from 'react';
import {repositoryURL} from './urls';
import type {Repo,RepositoryBoard} from './repositories';

const failed:Record<string,string>={timeout:'Git did not finish in time','git-error':'Git could not read it'};
export const unresolved:Record<string,string>={'no-folder':'no session is running and no chart folder is known','not-a-checkout':'its folder is not inside a Git checkout','unreadable':'reading its folder or repository did not finish'};

// Ages are whole minutes, hours or days at the time the board was made.
const age=(at:number,since:number)=>{if(!since||!at)return '—';const s=Math.max(0,at-since);return s<3600?Math.floor(s/60)+' min':s<172800?Math.floor(s/3600)+' h':Math.floor(s/86400)+' d'};

type Row={repo:Repo;name:string;owners:string[];hosts:string;worktrees:number|null;branches:number|null;merged:number|null;pushed:number|null;unpushed:number|null;open:number|null;oldest:number;last:number;scanned:number};
function row(r:Repo):Row{
 const s=r.Summary;
 return {repo:r,name:r.Name,owners:r.Owners||[],hosts:(r.Hosts||[]).join(', '),worktrees:s?s.Worktrees:null,branches:s?s.Branches:null,merged:s?s.Merged:null,pushed:s?s.Pushed:null,unpushed:s?s.Unpushed:null,open:r.Remote?r.Remote.Open:null,oldest:r.Remote?.OldestOpen?Date.parse(r.Remote.OldestOpen.CreatedAt)/1000:0,last:s?.LastCommit||r.LocalHead.At,scanned:r.ScannedAt||0};
}
type Key='name'|'owners'|'hosts'|'worktrees'|'branches'|'merged'|'pushed'|'unpushed'|'open'|'oldest'|'last'|'scanned';
const columns:[Key,string][]=[['name','Repository'],['owners','Seats'],['hosts','Host'],['worktrees','Worktrees'],['branches','Branches'],['merged','Merged, not deleted'],['pushed','Pushed'],['unpushed','Unpushed'],['open','Open PRs'],['oldest','Oldest PR'],['last','Last commit'],['scanned','Scanned']];
// An unknown value sorts last whichever way the column runs.
function compare(a:Row,b:Row,key:Key,down:boolean){
 const value=(r:Row)=>key==='name'?r.name.toLowerCase():key==='owners'?r.owners.join(' '):key==='hosts'?r.hosts:key==='oldest'?(r.oldest?-r.oldest:null):key==='last'?r.last||null:key==='scanned'?r.scanned||null:r[key];
 const x=value(a),y=value(b);
 if(x===y)return a.name.localeCompare(b.name);
 if(x===null||x==='')return 1;
 if(y===null||y==='')return -1;
 return (x<y?-1:1)*(down?-1:1);
}
const sum=(rows:Row[],key:'worktrees'|'branches'|'merged'|'pushed'|'unpushed'|'open')=>rows.reduce((n,r)=>n+(r[key]||0),0);

export function RepositoryTable({board}:{board:RepositoryBoard}){
 const [key,setKey]=useState<Key>('unpushed'),[down,setDown]=useState(true),[filter,setFilter]=useState('');
 const all=(board.Repos||[]).map(row),wanted=filter.trim().toLowerCase();
 const rows=all.filter(r=>!wanted||[r.name,r.hosts,...r.owners].some(v=>v.toLowerCase().includes(wanted))).sort((a,b)=>compare(a,b,key,down));
 const counted=rows.filter(r=>r.branches!==null).length,asked=rows.filter(r=>r.open!==null).length,slugged=rows.filter(r=>r.repo.Slug).length;
 const uncounted=rows.reduce((n,r)=>n+(r.repo.Summary?.Uncounted||0),0);
 const choose=(k:Key)=>{if(k===key)setDown(!down);else{setKey(k);setDown(k!=='name'&&k!=='owners'&&k!=='hosts')}};
 const number=(v:number|null)=>v===null?'—':v;
 return <>
 <div className="controls"><label className="search"><input aria-label="Filter repositories" placeholder="Filter by repository, seat or host" value={filter} onChange={e=>setFilter(e.target.value)}/></label></div>
 {!!board.Pending&&<p className="repo-note" role="status">{board.Pending} found and not yet read; totals do not include {board.Pending===1?'it':'them'}.</p>}
 {counted<rows.length&&<p className="repo-note" role="status">Branch totals cover {counted} of {rows.length} repositories.</p>}
 {asked<slugged&&<p className="repo-note" role="status">Open pull requests cover {asked} of {slugged} repositories on GitHub.</p>}
 {!!uncounted&&<p className="repo-note" role="status">{uncounted} branch{uncounted===1?'':'es'} could not be counted and are in neither Pushed nor Unpushed.</p>}
 <div className="tablewrap repowrap"><table className="repotable">
 <thead><tr>{columns.map(([k,label])=><th key={k} aria-sort={k===key?(down?'descending':'ascending'):'none'}><button className="colsort" onClick={()=>choose(k)}>{label}{k===key?(down?' ↓':' ↑'):''}</button></th>)}</tr>
 <tr className="totals"><th>Total · {rows.length}</th><th/><th/><th>{sum(rows,'worktrees')}</th><th>{sum(rows,'branches')}</th><th>{sum(rows,'merged')}</th><th>{sum(rows,'pushed')}</th><th>{sum(rows,'unpushed')}</th><th>{asked?sum(rows,'open'):'—'}</th><th/><th/><th/></tr></thead>
 <tbody>{rows.map(r=>{const s=r.repo.Summary;return <tr key={r.repo.ID}>
 <td><a href={repositoryURL(r.repo.ID)}><strong>{r.name}</strong></a>{r.repo.Failed&&<small role="note">Scan failed: {failed[r.repo.Failed]||r.repo.Failed}</small>}{s?.Shallow&&<small role="note">Shallow clone: unpushed may be low</small>}{s?.Partial&&<small role="note">More branches than were read</small>}</td>
 <td title={r.owners.join(', ')}>{r.owners[0]||'—'}{r.owners.length>1?' +'+(r.owners.length-1):''}</td>
 <td>{r.hosts||'—'}</td><td>{number(r.worktrees)}</td><td>{number(r.branches)}</td><td>{number(r.merged)}</td><td>{number(r.pushed)}</td>
 <td>{number(r.unpushed)}{!!s?.Uncounted&&<small>{s.Uncounted} not counted</small>}</td>
 <td>{number(r.open)}{r.open===null&&<small>{r.repo.Slug?r.repo.GitHubStatus:'No GitHub origin'}</small>}</td>
 <td>{age(board.At,r.oldest)}</td><td>{age(board.At,r.last)}</td><td>{age(board.At,r.scanned)}</td></tr>})}</tbody></table></div>
 {!rows.length&&<p className="repo-note">No repository matches.</p>}
 </>;
}
