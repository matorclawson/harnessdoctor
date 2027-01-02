'use client';
import {band,inTab,tabOf} from './tabs';
import {Management,signingOut} from './owner';
import Start from './start-guide';
import {sessionURL,repositoryURL} from './urls';
import {TransitionLog,type Transition} from './telemetry';
import Palette from './palette';
import { Repositories, SessionRepo, useRepositories, Worktree, type RepositoryBoard } from './repositories';
import { useEffect, useMemo, useRef, useState } from 'react';
import { FolderGit2, Asterisk, Terminal, Fingerprint, Activity, ArrowDownUp, ArrowUpRight, Search, Check, ChevronRight, Layers3, Menu, Monitor, Moon, Radio, Settings2, SlidersHorizontal, Sun } from 'lucide-react';
// The name people know a session by. Its ID, and so its address, stays with its pane.
const label = (s: {ID: string; Name?: string}) => s.Name || s.ID;
type Session = {
  ID: string;
  Name?: string;
  Doing?: string;
  CLI: string;
  Host: string;
  State: string;
  Rule: string;
  Hash: string;
  Since: number;
  Activity: number;
  At: number;
  Window: number;
  Config?: string;
  ConfigEmail?: string;
  Started?: number;
  Resets?: number;
  FlagSource?: string;
  FlagAt?: number;
  ProcessCount?: number;
  CPUTimeMS?: number;
  Usage: {
    Tokens: number;
    At: number;
    Model?: string; Latency?: number;
    Effort?: string; Version?: string; ModelAt?: number; ModelSince?: number; ModelOpen?: boolean;
  };
  Mail: null | {
    Unread: number;
    Pending: number;
    Oldest: number;
  };
};
type Detail = {
  Session: Session;
  History: {
    At: number;
    State: string;
    Rule: string;
    Hash: string;
  }[] | null;
  Points: {
    At: number;
    Tokens: number;
  }[] | null;
};
const names: Record<string, string> = { 'collector-stale':'Collector stale', 'collector-revoked':'Collector revoked', 'offline':'Offline', 'auth-required': 'Sign-in required', 'quota-exhausted': 'Usage limit reached', 'waiting-for-approval': 'Awaiting approval', 'context-heavy': 'Context heavy', 'idle-owing': 'Idle with open work', 'idle-ok': 'Idle', 'working': 'Working', 'gone': 'Process stopped', 'no-runner': 'No runner on this host', 'stale': 'Messages waiting', 'looping': 'Possible loop', 'unknown': 'Unknown' };
const reasons: Record<string, string> = {
  'context.tokens': 'The session holds more context than the configured limit.', 'idle.open-work': 'Idle past the configured limit while messages wait for it.',
  "permission.dialog": "The terminal is waiting for an approval decision.",
  "question.dialog": "The harness asked a question and waits for an answer.",
  "auth.prompt": "The harness is asking someone to sign in.",
  "quota.banner": "The harness reported that its usage limit was reached.",
  "context.empty": "This session was cleared or has just started: its transcript holds no turn yet.",
  "quota.agy": "Google agy reported in its log that its quota is used up.",
  "mail.unanswered": "This session is idle with messages waiting beyond the configured time limit.",
  "progress.unchanged": "The progress screen repeated without a new usage observation.",
  "context.threshold": "The most recent input crossed the context threshold for this session.",
  "process.missing": "The configured harness executable is absent from the pane process tree.",
  "pane.dead": "tmux reports that the pane process exited.",
  "pane.missing": "tmux no longer has this session or its pane.",
  "harness.exited": "The pane is still open, but only a shell runs in it.",
  "runner.absent": "Only this seat's mail listener runs on this machine.",
  "offline.closeout": "The seat closed out its work and was taken offline.",
  "offline.idle": "The seat was idle and was taken offline.",
  "offline.shutdown": "The seat was shut down.",
  "runner.headless": "A harness started by this seat's mail listener is running.",
  "processes.unavailable": "The collector could not read the process list, so it cannot say whether the session runs.",
  "pane.ambiguous": "The session has several panes and none is the recorded one.",
  "tmux.timeout": "tmux did not answer the collector in time.",
  "tmux.missing": "The collector could not find tmux.",
  "tmux.failed": "tmux reported an error to the collector.",
  "mail.unavailable": "This session is at the prompt. Message counts are unavailable.",
  "turn.progress": "The terminal shows a turn in progress.",
  "prompt.ready": "The terminal is at its input prompt.",
  "pane.unavailable": "The collector could not read the configured pane.",
  "capture.unavailable": "The collector could not capture the pane.",
  "activity.changed": "The collector detected a change in the terminal or token usage.",
  "screen.unrecognized": "The terminal did not match a configured rule."
};
// Why a state could not be told, and what to try.
const unknownWhy:Record<string,[string,string]>={'screen.unrecognized':['Screen not recognized','The state rules may be older than this harness. Upgrading the collector brings newer rules.'],'processes.unavailable':['Processes not readable','The collector could not run ps on that machine.'],'pane.unavailable':['Pane not readable','Check that the collector runs in the account that owns the tmux server.'],'capture.unavailable':['Pane not readable','tmux listed the pane but its screen could not be captured.'],'pane.ambiguous':['Several panes in this session','Its recorded pane is gone and the session has more than one. Register the pane to watch.'],'tmux.timeout':['tmux did not answer in time','The collector is degraded. See its log on that machine.'],'tmux.missing':['tmux not found','Check the PATH of the collector service.'],'tmux.failed':['tmux reported an error','The collector log on that machine has the message.'],'mail.unavailable':['Message service not answering','The session is at its prompt; whether messages wait is unknown.'],'collector.heartbeat':['Collector offline','No report for over a minute. Check the collector on its machine.']};
const why=(s:{State:string;Rule:string})=>s.State==='unknown'||s.State==='collector-stale'?unknownWhy[s.Rule]:undefined;
const noContext='Not available: no usage log is configured for this session.';
const noMail='Not available: no message service is configured.';
const read=(s:{FlagSource?:string;FlagAt?:number},t:number)=>s.FlagSource?s.FlagSource+(s.FlagAt?' · '+age(s.FlagAt,t)+' old':' · age unknown'):'source unknown';
const sinceModel=(s:Session,t:number)=>s.Usage.ModelSince?(s.Usage.ModelOpen?'at least ':'')+age(s.Usage.ModelSince,t):'unknown';
// What a session runs, each value with what it was read from and how old that is.
const runs=(s:Session,t:number):[string,string,string][]=>{const record=(at?:number)=>at?'transcript · '+age(at,t)+' old':'';return [
  ['Harness',s.CLI+' '+(s.Usage.Version||'version unknown'),!s.Usage.Version?'':s.CLI==='Codex'?'first record of the session file · age not stated':record(s.Usage.ModelAt)],
  ['Model of the latest turn',s.Usage.Model||'unknown',s.Usage.Model?record(s.Usage.ModelAt):''],
  ['Reasoning level',s.Usage.Effort||'unknown',s.Usage.Effort?record(s.Usage.ModelAt):''],
  ['On this model and level for',sinceModel(s,t),s.Usage.ModelSince?'transcript':''],
  ['Configuration folder',s.Config||'unknown',s.Config?'harness process records · '+age(s.At,t)+' old':''],
  ...(s.ConfigEmail?[['Config email',s.ConfigEmail,'that folder\u2019s settings, not necessarily the account billed · '+age(s.At,t)+' old'] as [string,string,string]]:[]),
  ['Harness process running for',s.Started?age(s.Started,t):'unknown',s.Started?'process table · '+age(s.At,t)+' old':''],
];};
const advice:Record<string,string>={'auth-required':'Sign in again in the session terminal.','quota-exhausted':'Check the usage reset time or available plan capacity.','waiting-for-approval':'Review the requested action in the terminal.','context-heavy':'Consider starting a fresh session before the next large task.','idle-owing':'Give the session its next step, or retire it.','looping':'Inspect recent progress before interrupting the session.','stale':'Check the waiting messages and whether the session can receive them.','gone':'Check the harness process on its host.','no-runner':'If this seat should run on this machine, start its session or runner.'};
const age = (ts: number, t: number) => {
  if (!ts)
    return '—'; const n = Math.max(0, t - ts); return n < 60 ? n + 's' : n < 3600 ? Math.floor(n / 60) + 'm' : n < 86400 ? Math.floor(n / 3600) + 'h' : Math.floor(n / 86400) + 'd';
};
const tokens = (n: number) => new Intl.NumberFormat('en', { notation: 'compact', maximumFractionDigits: 1 }).format(n);
const clock = (n: number) => new Date(n * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
// A request that is never answered would stall the feed without failing it.
const within = (signal: AbortSignal, ms: number) => AbortSignal.any([signal, AbortSignal.timeout(ms)]);
async function get(path: string, signal?: AbortSignal) {
  const res = await fetch(path, { signal, cache: 'no-store' }); if (!res.ok)
    throw Error(String(res.status)); return res.json();
}
// An idle session with an empty context is parked: it was cleared or has just
// started, and holds nothing from earlier work.
const isParked = (s: string, rule?: string) => s === 'idle-ok' && rule === 'context.empty';
const stateName = (s: string, rule?: string) => isParked(s, rule) ? 'Parked' : names[s] || s;
function Badge({ s, rule }: {
  s: string;
  rule?: string;
}) {
  return <span className={'badge ' + band(s)}>
    <i />{stateName(s, rule)}</span>;
}
function Meter({ s }: {
  s: Session;
}) {
  return <span className="meter">
    <span title={isParked(s.State,s.Rule)?'Empty: no turn yet':!s.Usage.At?noContext:s.Window?tokens(s.Usage.Tokens)+" of "+tokens(s.Window)+" tokens":"Context tokens"}>{s.Usage.At || isParked(s.State,s.Rule) ? tokens(s.Usage.Tokens) : '—'}</span>
    <b>
      <i style={{ width: (s.Window ? Math.min(100, 100 * s.Usage.Tokens / s.Window) : 0) + '%', background: s.State === 'context-heavy' ? 'var(--orange)' : undefined }} />
    </b>
  </span>;
}
const focusOpener = () => document.querySelector<HTMLButtonElement>('.mobilehead button')?.focus();
export type PageData={route:string;tree:string;repo:string;title:string;sessions:Session[];health:{activityAvailable?:boolean;collectors?:number;devices?:string;release?:string;upgraded?:string;collectorVersion?:string;preAgyCollector?:boolean;recovery?:string;conflicts?:string[]|null;stale?:string[]|null;split?:boolean;github?:string;demo:boolean;version:string};detail:Detail|null;repos:RepositoryBoard;cursor:number};
export default function Board({initial}:{initial:PageData}) {
  const route=initial.route;
  const sortLabels:Record<string,string>={priority:'Priority',age:'Oldest state',context:'Context',name:'Session name',active:'Last active'};
  // The direction each sort starts in. The URL names a direction only when it differs.
  const startDir:Record<string,string>={Priority:'asc','Oldest state':'asc',Context:'desc','Session name':'asc','Last active':'desc'};
  const columns:Record<string,string>={'Session / harness':'Session name',State:'Priority','In state':'Oldest state',Context:'Context','Last active':'Last active'};
  const harnessKey=(s:string)=>s.toLowerCase().replaceAll(' ','-');
  const params=new URLSearchParams(window.location.search);
  const [changes,setChanges]=useState<Transition[]>([]);
  const [position,setPosition]=useState(initial.cursor);
  const quickSearch=useRef<HTMLInputElement>(null);
  const [observations,setSessions]=useState(initial.sessions), [health,setHealth]=useState(initial.health),[status,setStatus]=useState('Connected'),[detail,setDetail]=useState(initial.detail),[detailError,setDetailError]=useState(false);
  const [lines,setLines]=useState<Record<string,string>>({});
  useEffect(()=>{
    if(!health.activityAvailable)return;
    let active=true,timer:number;
    async function refresh(){
      try{
        const r=await fetch('/api/activity',{cache:'no-store',signal:AbortSignal.timeout(4000)});
        const data=r.ok?await r.json():null;
        if(active)setLines(data?.on?data.lines:{});
      }catch{if(active)setLines({})}
      if(active)timer=window.setTimeout(refresh,5000);
    }
    void refresh();
    return ()=>{active=false;clearTimeout(timer)};
  },[health.activityAvailable]);
  const sessions=useMemo(()=>observations.map(s=>lines[s.ID]?{...s,Doing:lines[s.ID]}:s),[observations,lines]);
  // When the monitor last answered. While it is away, what is on screen is this old.
  const [heard,setHeard]=useState(0);
  // Unknown for a reason of its own. A tmux that cannot be read is said per host.
  const unrecognized=sessions.filter(s=>s.State==='unknown'&&!s.Rule.startsWith('tmux.'));
  const [query,setQuery]=useState(params.get('q')||''),[filter,setFilter]=useState(params.get('status')||'all'),[sort,setSort]=useState(sortLabels[params.get('sort')||'priority']||'Priority'),[cli,setCli]=useState(initial.sessions.find(s=>harnessKey(s.CLI)===harnessKey(params.get('harness')||''))?.CLI||params.get('harness')||'All harnesses');
  const [dir,setDir]=useState(['asc','desc'].includes(params.get('dir')||'')?params.get('dir')!:'');
  const direction=dir||startDir[sort];
  // A column header sorts by it, and a second click turns the order around.
  const sortBy=(next:string)=>{const turned=direction==='asc'?'desc':'asc';setDir(next===sort&&turned!==startDir[next]?turned:'');setSort(next)};
  const [theme,setTheme]=useState('Light'),[mobile,setMobile]=useState(false),[t,setTime]=useState(Math.floor(Date.now()/1000));
  const {board:repoBoard,offline:repoOffline}=useRepositories(initial.repos);
  // Rows are drawn a page at a time. The count is in the address, so that Back returns to the same
  // place; a new search, filter or order starts again.
  const PAGE=100,listed=[query,filter,cli,sort,dir].join('\n');
  const [drawn,setDrawn]=useState(()=>({listed,rows:Math.min(10000,Math.max(PAGE,Number(params.get('rows'))||0))}));
  if(drawn.listed!==listed)setDrawn({listed,rows:PAGE});
  const rowLimit=drawn.listed===listed?drawn.rows:PAGE;
  // After Show more, focus goes to the first row it added: the rows are above the button, and the last press removes it.
  const added=useRef<number|null>(null);
  useEffect(()=>{if(added.current===null)return;
   document.querySelectorAll<HTMLAnchorElement>('.content .tablewrap tbody tr td:first-child>a:first-child')[added.current]?.focus({preventScroll:true});
   added.current=null;
  },[rowLimit]);
  useEffect(()=>{if(route!==''&&route!=='attention')return;
   const url=new URL(location.href);
   for(const [key,value,base] of [['q',query,''],['harness',harnessKey(cli),'all-harnesses'],['sort',Object.keys(sortLabels).find(k=>sortLabels[k]===sort)||'priority','priority'],['status',filter,'all'],['dir',dir,''],['rows',String(rowLimit),String(PAGE)]]){
    if(value===base)url.searchParams.delete(key);else url.searchParams.set(key,value)
   }
   if(url.href!==location.href)history.replaceState(history.state,'',url);
  },[query,cli,sort,dir,filter,route,rowLimit]);
  // On a phone the tabs scroll sideways: bring the chosen one into view, without moving the page.
  useEffect(()=>{const chosen=document.querySelector<HTMLElement>('.content .tabs [aria-pressed=true]'),bar=chosen?.parentElement;
   if(!chosen||!bar)return;
   const tab=chosen.getBoundingClientRect(),row=bar.getBoundingClientRect();
   bar.scrollLeft+=Math.min(0,tab.left-row.left)||Math.max(0,tab.right-row.right);
  },[filter,route,sessions.length]);
  const checkoutBySession=useMemo(()=>{
    const entries=new Map<string,{repo:string;branch:string;id:string}>();
    for(const repo of repoBoard?.Repos||[])for(const tree of repo.Trees||[])for(const id of tree.Sessions||[])entries.set(id,{repo:repo.Name,branch:tree.Branch||'Detached HEAD',id:repo.ID});
    return entries;
  },[repoBoard]);
  const isRepo=route==="repositories"||route.startsWith("repository/")||route==="worktree";
  useEffect(() => {
    document.title=initial.title+" · Harnessdoctor"; const saved = localStorage.getItem('hd-theme') || 'Light'; setTheme(saved); setTime(Math.floor(Date.now() / 1000)); const tick = setInterval(() => setTime(Math.floor(Date.now() / 1000)), 1000); function key(ev: KeyboardEvent) {
      if(ev.key==='f'&&!ev.metaKey&&!ev.ctrlKey&&!ev.altKey&&!document.querySelector('dialog[open]')&&!document.activeElement?.matches('input,textarea,select,[contenteditable]')&&(quickSearch.current||document.querySelector('.quick-find input'))){
       ev.preventDefault();const input=quickSearch.current??document.querySelector<HTMLInputElement>('.quick-find input');input?.focus();input?.select();
      }
      if (ev.key === 'Escape') {
        // Focus that was in the drawer or on its scrim goes back to the button that opened it.
        if (document.activeElement?.closest('aside.open, .scrim')) focusOpener();
        setMobile(false);
      }
    } addEventListener('keydown', key); return () => { removeEventListener('keydown', key); clearInterval(tick); };
  }, []);
  useEffect(()=>{const system=window.matchMedia('(prefers-color-scheme: dark)');
   const apply=()=>{document.documentElement.dataset.zeoTheme=theme==='Dark'||(theme==='System'&&system.matches)?'dark':'light'};
   apply();system.addEventListener('change',apply);return()=>system.removeEventListener('change',apply);
  },[theme]);
  useEffect(()=>{
    const controller=new AbortController(),signal=controller.signal;
    let cursor=initial.cursor,es:EventSource|undefined;
    const rows=new Map(initial.sessions.map(s=>[s.ID,s]));
    const accept=(v:{cursor:number,changes?:Session[]})=>{
      if(signal.aborted)return;
      cursor=v.cursor;setStatus('Connected');setHeard(Date.now());
      if(!v.changes?.length)return;
      const delta:Transition[]=[];
      v.changes.forEach((s,index)=>{
        const previous=rows.get(s.ID);
        if(!previous||previous.State!==s.State||previous.Rule!==s.Rule){
          delta.push({id:s.ID,name:label(s.Name?s:previous??s),previous:previous?stateName(previous.State,previous.Rule):'New',next:s.State==='retired'?'Retired':stateName(s.State,s.Rule),at:s.At,source:s.FlagSource||'',position:v.cursor-v.changes!.length+index+1});
        }
        if(s.State==='retired')rows.delete(s.ID);else rows.set(s.ID,s);
      });
      setPosition(cursor);
      if(delta.length){delta.reverse();setChanges(old=>delta.concat(old).slice(0,100))}
      setSessions([...rows.values()]);
    };
    const recover=async()=>{
      es?.close();
      while(!signal.aborted){
        try{
          const v=await get('/api/watch?cursor='+cursor,within(signal,35000));
          accept(v);if('EventSource' in window){open();return}
        }catch(e){
          if(signal.aborted)return;
          if(e instanceof Error&&e.message==='401'&&!signingOut){location.assign('/login?next='+encodeURIComponent(location.pathname+location.search));return}
          if(e instanceof Error&&['410','409','503'].includes(e.message)){
            setStatus(e.message==='503'?'History unavailable · retrying':'History gap · reload to resync');
            if(e.message!=='503')return;
          }else setStatus('Reconnecting');await new Promise(r=>setTimeout(r,1200));
        }
      }
    };
    function open(){
      if(signal.aborted)return;
      es=new EventSource('/api/stream?cursor='+cursor);
      es.onmessage=e=>accept(JSON.parse(e.data));
      es.addEventListener('discontinuity',e=>{
        es?.close();
        const failure=JSON.parse(e.data);
        if(failure.code==='retained_read_failed'){setStatus('History unavailable · retrying');void recover()}
        else setStatus('History gap · reload to resync');
      });
      es.onerror=()=>{setStatus('Reconnecting');void recover()};
    }
    setHeard(Date.now());
    if('EventSource' in window)open();else void recover();
    const timer=setInterval(async()=>{try{const h=await get('/api/health',within(signal,8000));if(!signal.aborted){setHealth(h);if(es?.readyState===1 && h.cursor===cursor){setStatus("Connected");setHeard(Date.now())}}}catch{if(!signal.aborted)setStatus('Reconnecting')}},10000);
    return()=>{clearInterval(timer);controller.abort();es?.close()};
  },[]);
  const selected = route.startsWith('session/') ? route.slice(8) : route.startsWith('seat/') ? route.slice(5) : '';
  const current = sessions.find(s => s.ID === selected);
  // The repository inventory has a feed of its own, which can fail alone.
  const lost = status !== 'Connected' || (repoOffline && (route==="repositories"||route.startsWith("repository/")||route==="worktree"));
  const shown = (id: string) => sessions.find(s => s.ID === id)?.Name || id;
  useEffect(() => {
    if (!selected)
      return; const c = new AbortController(); setDetailError(false); get('/api/sessions/' + encodeURIComponent(selected), c.signal).then(setDetail).catch(() => {
        if (!c.signal.aborted)
          setDetailError(true);
      }); return () => c.abort();
  }, [selected, current?.At, current?.State, status]);
  const attention = sessions.filter(s => band(s.State) === 'attention'), active = sessions.filter(s => s.State === 'working'), idle = sessions.filter(s => s.State === 'idle-ok'), hosts = new Set(sessions.map(s => s.Host)), stuck = sessions.filter(s => s.State === 'unknown' && s.Rule === 'screen.unrecognized' && t - s.Since > 180);
  // Stopped processes are dead: they are not among the sessions this overview counts or draws.
  const liveSessions = sessions.filter(s => s.State !== 'gone'), stoppedCount = sessions.length - liveSessions.length;
  const focus = route === 'attention';
  // With no reading in any row the column says nothing. It is hidden, not removed: the narrow layout counts cells.
  const mailCell = sessions.some(s => s.Mail && s.State !== 'offline') ? undefined : 'nomail';
  const subset = focus ? attention : sessions;
  const harnessSubset = subset.filter(s => cli === 'All harnesses' || s.CLI === cli);
  const harnessAttention = attention.filter(s => cli === 'All harnesses' || s.CLI === cli);
  const harnessStuck = stuck.filter(s => cli === 'All harnesses' || s.CLI === cli);
  const list = subset.filter(s => (filter === 'stuck' ? stuck.includes(s) : inTab(filter, s.State, !!query)) && (cli === 'All harnesses' || s.CLI === cli) && (s.ID + ' ' + (s.Name||'') + ' ' + s.Host + ' ' + s.CLI + ' ' + (checkoutBySession.get(s.ID)?.repo||'') + ' ' + (checkoutBySession.get(s.ID)?.branch||'') + ' ' + names[s.State]).toLowerCase().includes(query.toLowerCase())).sort((a, b) => {
    const priority = (s: Session) => ({ attention: 0, unknown: 1, working: 2, 'idle-ok': 3, stopped: 5 }[band(s.State)] ?? 4);
    // Never seen active goes last, whichever way round.
    if (sort === 'Last active' && !a.Activity !== !b.Activity) return a.Activity ? -1 : 1;
    const ascending = sort === 'Context' ? a.Usage.Tokens - b.Usage.Tokens
      : sort === 'Session name' ? label(a).localeCompare(label(b))
      : sort === 'Oldest state' ? a.Since - b.Since
      : sort === 'Last active' ? a.Activity - b.Activity
      : priority(a) - priority(b) || a.Since - b.Since;
    return (direction === 'desc' ? -ascending : ascending) || label(a).localeCompare(label(b));
  });
  // One pill for each reason a session needs attention, the most frequent first. A chosen pill stays while it is empty.
  const reasonPills=([...new Set([...harnessAttention.map(s=>s.State),...(filter in advice?[filter]:[])])].map(v=>[v,names[v],harnessAttention.filter(s=>s.State===v).length] as [string,string,number]).sort((a,b)=>b[2]-a[2]||a[1].localeCompare(b[1])))
    .concat(!focus&&(harnessStuck.length>0||filter==='stuck')?[['stuck','Screen not recognized',harnessStuck.length]]:[]);
  function reset() { setQuery(''); setFilter('all'); setCli('All harnesses'); }
  const where = route==='devices'?'Devices':route==='start'?'Get started':isRepo ? 'Repositories' : route === 'settings' ? 'Settings' : selected ? 'Session details' : focus ? 'Needs attention' : 'Sessions';
  // The trail follows the address: each parent is a link, and the last names what is open.
  const openRepo = repoBoard?.Repos?.find(r => r.ID === (route==='worktree' ? initial.repo : route.slice(11)));
  const trail: [string, string?][] = selected ? [['Sessions','/sessions'],[current ? label(current) : selected]]
    : route==='worktree' ? [['Repositories','/repositories'],[openRepo?.Name||'Repository',openRepo&&repositoryURL(openRepo.ID)],[openRepo?.Trees?.find(x => x.ID===initial.tree)?.Branch||'Worktree']]
    : route.startsWith('repository/') ? [['Repositories','/repositories'],[openRepo?.Name||'Repository']]
    : route==='settings' ? [['Settings']]
    : focus ? [['Sessions','/sessions'],[where]] : [[where]];
  // Get started helps until the first machine is connected; after that its commands live behind Add device.
  const showStart = health.split ? !health.collectors : !sessions.length;
  const link = (key:string,label:string,icon:React.ReactNode,count?:number,dot?:string) => <a href={'/'+(key||'sessions')} className={'navlink '+((route===key||(key==='repositories'&&isRepo)||(key===''&&!!selected))?'chosen':'')}>{icon}<span>{label}</span>{count!==undefined&&<b>{count}</b>}{dot&&<i className={'dot '+dot} title={'Device status: '+dot}/>}</a>;
  const places=[{title:'Sessions',detail:'Page',href:'/sessions'},{title:'Needs attention',detail:'Page',href:'/attention'},{title:'Repositories',detail:'Page',href:'/repositories'},
    ...(health.split?[{title:'Devices',detail:'Page',href:'/devices'}]:[]),{title:'Settings',detail:'Page · updates, version and releases',href:'/settings/updates'},{title:'Get started',detail:'Page · help and commands',href:'/start'},
    ...sessions.map(s=>({title:label(s),detail:['Session',stateName(s.State,s.Rule),s.CLI,s.Host,s.Usage.Model,s.Name&&s.ID,s.Doing].filter(Boolean).join(' · '),href:sessionURL(s.ID)})).map((item,i)=>{const at=checkoutBySession.get(sessions[i].ID);return at?{...item,detail:[item.detail,at.repo,at.branch].filter(Boolean).join(' · ')}:item}),
    ...(repoBoard?.Repos||[]).map(r=>({title:r.Name,detail:['Repository',r.Slug,...(r.Hosts||[])].join(' · '),href:repositoryURL(r.ID)}))];
  const choose=(v:string)=>{setTheme(v);localStorage.setItem('hd-theme',v)};
  const dark=theme==='Dark'||(theme==='System'&&window.matchMedia('(prefers-color-scheme: dark)').matches);
  return <div className="shell">
    <header className="mobilehead">
      <button aria-label="Open navigation" onClick={() => setMobile(!mobile)}>
        <Menu />
      </button>
      <a className="brand" href="/"><span className="emblem" aria-hidden="true"><Activity size={17} strokeWidth={1.75}/></span>Harnessdoctor</a></header>{mobile && <button className="scrim" aria-label="Close navigation" onClick={() => { focusOpener(); setMobile(false); }} />}
    <aside className={mobile ? 'open' : ''}>
      <a className="brand" href="/">
        <span className="emblem" aria-hidden="true"><Activity size={17} strokeWidth={1.75}/></span>Harnessdoctor</a>
      <span className="modelplate">ZEO-HD // TELEMETRY</span>
      <small className="sectionlabel">MODULES</small>
      <nav>{link('', 'Sessions', <Layers3 />)}{link('repositories', 'Repositories', <FolderGit2/>)}{health?.split && link('devices', 'Devices', <Radio/>, undefined, health.devices)}{link('settings', 'Settings', <Settings2 />)}{showStart && link('start','Get started',<Terminal/>)}</nav>
      <div className="sidefoot">
        {/* A split server has one owner and renders /settings itself; its security section signs out. A local monitor has no sign-in. */}
        <a className="userchip" href={health.split&&!health.demo?'/settings/security':'/settings/about'}>
          <span className="monogram" aria-hidden="true">{health.demo?'D':health.split?'O':'L'}</span>
          <span><strong>{health.demo?'Demo':health.split?'Owner':'Local'}</strong><small>{health.demo?'Sample sessions':health.split?'Signed in':'No sign-in'}</small></span>
        </a>
        {!showStart&&<a className="help" href="/start">Help</a>}
      </div>
    </aside>
    <main className={lost ? 'lost' : undefined}>
      <header className="top">
        <span>
          <nav className="crumbs" aria-label="Breadcrumb"><ol>{trail.map(([text,href],i)=><li key={i}>{i>0&&<ChevronRight size={13} aria-hidden="true"/>}{href?<a href={href}>{text}</a>:<strong aria-current="page" title={String(text)}>{text}</strong>}</li>)}</ol></nav>
        </span>
        <div className="topactions">
          <Palette items={places} />
          <button type="button" className="themetoggle" aria-label={dark?'Switch to the light theme':'Switch to the dark theme'} onClick={()=>choose(dark?'Light':'Dark')}>{dark?<Moon size={14}/>:<Sun size={14}/>}<span>{dark?'Dark':'Light'}</span></button>
          <span className={'live ' + (status === 'Connected' ? 'online' : '')}>
            <i />{status}{health.demo && " · Demo"}</span>
        </div>
      </header>
      {lost && <p className="lostnote" role="alert"><strong>{status==='Connected'?'Repository inventory is not updating.':'Connection lost.'}</strong> What is shown may be out of date{status!=='Connected'&&heard>0&&<>: the monitor last answered at {new Date(heard).toLocaleTimeString([], {hour:'numeric',minute:'2-digit'})}</>}. {status.startsWith('History gap')?'Reload the page to catch up.':'Trying again.'}</p>}
      <div className="content">{route==="start"?<Start demo={health.demo} split={health.split}/>:route==="worktree"?<Worktree board={repoBoard} id={initial.repo} treeID={initial.tree} demo={health.demo} shown={shown}/>:isRepo?<Repositories board={repoBoard} id={route.startsWith('repository/')?route.slice(11):''} demo={health.demo} offline={repoOffline} shown={shown} seats={sessions} github={health.github}/>:route==='settings'||route==='devices'?<Management devices={route==='devices'} health={health}/> : selected ? <>
        <h1 title={current?label(current):selected}>{current?label(current):selected}</h1>{detailError ? <p>Session details unavailable.</p> : detail?.Session.ID === selected ? <SessionView d={detail} doing={status==='Connected'?current?.Doing:undefined} t={t} checkout={<SessionRepo board={repoBoard} session={selected} demo={health.demo} shown={shown}/>} /> : <p>Loading session evidence…</p>}</> : <>
        <div className="title">
          <div>
            <h1>{where}</h1>
          </div>
          <span className="host">
            <Monitor size={15} />{hosts.size} {hosts.size === 1 ? 'host' : 'hosts'}</span>
        </div>
        {!focus && health.preAgyCollector && <section className="panel setting" role="alert"><h2>Collector upgrade needed for agy</h2><p>Collector build 92adcf2 predates agy support. Older collectors can show agy sessions as Codex or without a model; upgrade them to report agy accurately.</p></section>}
        {health.recovery && <p role="alert">{health.recovery}</p>}
        {health.conflicts?.map(c=><p key={c}>Session ID conflict · {c}</p>)}
        {health.stale?.map(id=><p key={id}><a href="/devices">Collector {id} missed its heartbeat</a></p>)}
        {health.split && health.collectors===0 && <section className="panel setting"><h2>Connect your first machine</h2><p>No collector is paired yet, so there are no sessions to show.</p><a href="/connect"><strong>Connect a machine</strong> <ArrowUpRight size={14}/></a></section>}
        {[...new Set(sessions.filter(s=>s.State==='unknown'&&s.Rule.startsWith('tmux.')).map(s=>s.Host))].map(host=><section key={host} className="panel setting" role="alert"><h2>Collector degraded on {host}</h2><p>It cannot read tmux for {sessions.filter(s=>s.Host===host&&s.Rule.startsWith('tmux.')).length} of its sessions, so their states are unknown: {unknownWhy[sessions.find(s=>s.Host===host&&s.Rule.startsWith('tmux.'))!.Rule]?.[0]||'tmux could not be read'}.</p></section>)}
        {!focus && unrecognized.length*2>sessions.length && <section className="panel setting" role="alert"><h2>{unrecognized.length} of {sessions.length} sessions have an unknown state</h2><p>{[...new Set(unrecognized.map(s=>why(s)?.[0]||'No reason recorded'))].join(', ')}. If screens are not recognized, the state rules may be out of date for these harness versions; upgrade the collector. Open a session to see the rule and screen fingerprint.</p></section>}
        {!focus && <div className="overview-panels">
          <section className="monitor-card" aria-label="Sessions grouped by harness">
            <div className="card-head"><h2>Harness activity</h2><TransitionLog changes={changes} cursor={position} status={status}/></div>
            <div className="readouts" role="group" aria-label="Fleet state">
             {([['all','Monitored'],['attention','Needs attention'],['working','Working'],['idle-ok','Idle'],['unknown','Unknown'],['offline','Offline'],['stopped','Stopped']] as const).map(([key,title])=>{
              const count=key==='all'?liveSessions.length:sessions.filter(s=>tabOf(s.State)===key).length;
              if(!count&&['unknown','offline','stopped'].includes(key))return null;
              return <button type="button" data-kind={key} key={key} aria-pressed={filter===key&&!query&&cli==='All harnesses'} onClick={()=>{reset();setFilter(key)}}><strong>{count}</strong><span><i/>{title}</span></button>
             })}
            </div>
            <div className="harness-grid">{(()=>{
              const tools=[...new Set(liveSessions.map(s=>s.CLI))].sort().map(tool=>({tool,group:liveSessions.filter(s=>s.CLI===tool).sort((a,b)=>label(a).localeCompare(label(b)))}));
              // One mark per session reads as a barcode in a large fleet: then each harness is one bar of proportions.
              const crowded=tools.some(t=>t.group.length>60);
              return tools.map(({tool,group})=><div className="instrument" key={tool}><span>{tool}</span>{crowded
                ?<div className="shares">{['attention','working','idle-ok','unknown','offline'].map(v=>{const n=group.filter(s=>tabOf(s.State)===v).length,text=tool+': '+n+' '+({attention:'need attention',working:'working','idle-ok':'idle',unknown:'unknown',offline:'offline'} as Record<string,string>)[v];return n?<a key={v} className={v} style={{flexGrow:n}} href={'/sessions?status='+v+'&harness='+harnessKey(tool)} title={text} aria-label={text}/>:null})}</div>
                :<div className="cells">{group.map(s=><a href={sessionURL(s.ID)} key={s.ID} className={tabOf(s.State)} title={label(s)+' · '+stateName(s.State,s.Rule)} aria-label={label(s)+' · '+stateName(s.State,s.Rule)}/>)}</div>}<small>{group.length}</small></div>);
            })()}</div>
          </section>
        </div>}
        <div className="tabletitle">
          <h2>{focus ? 'Sessions to review' : 'Sessions'}</h2>
        </div>
        <div className="controls fleet-controls">
          <label className="quick-find"><Search size={15}/><input ref={quickSearch} type="search" value={query} aria-label="Filter sessions" placeholder="Find session, host, repo or branch" onChange={e=>setQuery(e.target.value)} onKeyDown={e=>{if(e.key==='Escape')setQuery('')}}/><kbd>F</kbd></label>
          {(query||filter!=='all'||cli!=='All harnesses')&&<button className="reset-all" onClick={reset}>Reset filters</button>}
          <label>
            <SlidersHorizontal size={14} />
            <select aria-label="Harness" value={cli} onChange={e => setCli(e.target.value)}>{['All harnesses', ...new Set(sessions.map(s=>s.CLI))].map(v => <option key={v}>{v}</option>)}</select>
          </label>
          <label className="sortpick">
            <ArrowDownUp size={14} />
            <select aria-label="Sort sessions" value={sort} onChange={e => {setSort(e.target.value); setDir('')}}>{['Priority', 'Last active', 'Oldest state', 'Context', 'Session name'].map(v => <option key={v}>{v}</option>)}</select>
          </label>
        </div>
        {query && <p className="search-filter" role="status">Search: <strong>{query}</strong> · Filtered: {list.length} of {harnessSubset.length} <button type="button" onClick={() => setQuery('')}>Clear search</button></p>}
        <div className="tabs" role="group" aria-label="Filter by state">{(focus?[['all','All']]:[['all', 'All sessions'], ['attention', 'Needs attention'], ['working', 'Working'], ['idle-ok', 'Idle'], ...(sessions.some(s => s.State === 'unknown') ? [['unknown', 'Unknown']] : []), ...(filter === 'stopped' || sessions.some(s => s.State === 'gone') ? [['stopped', 'Stopped']] : []), ...(filter === 'offline' || sessions.some(s => s.State === 'offline') ? [['offline', 'Offline']] : [])]).map(([v, l]) => <button aria-pressed={filter === v} onClick={() => setFilter(v)} key={v}>{l} <small>{harnessSubset.filter(s=>inTab(v,s.State,false)).length}</small></button>)}
          {reasonPills.map(([v,l,n])=><button className="reasonpill" aria-pressed={filter === v} onClick={() => setFilter(filter===v?'all':v)} title={v==='stuck'?'Unknown for 3 minutes or more because the screen is not recognized':undefined} key={v}>{l} <small>{n}</small></button>)}</div>
        {list.length ? <div className="tablewrap">
          <table>
            <thead>
              <tr>{['Session / harness', 'State', 'Model', 'In state', 'Context', 'Last active', 'Messages'].map(k => { const by = columns[k]; return by
                ? <th key={k} aria-sort={sort === by ? (direction === 'asc' ? 'ascending' : 'descending') : undefined}><button className="colsort" onClick={() => sortBy(by)}>{k}{sort === by ? (direction === 'asc' ? ' ↑' : ' ↓') : ''}</button></th>
                : <th key={k} className={k === 'Messages' ? mailCell : undefined}>{k}</th>})}</tr>
            </thead>
            <tbody>{list.slice(0,rowLimit).map(s => <tr key={s.ID}>
              <td>
                <a href={sessionURL(s.ID)}>
                  <span className={"toolmark "+(s.CLI==="Claude Code"?"claude":"codex")} aria-hidden="true">{s.CLI==="Claude Code"?<Asterisk size={19}/>:<Terminal size={17}/>}</span><span><strong>{label(s)}</strong><small>{s.CLI} · {s.Host}{label(s).includes('-gate-')?' · job':''}</small></span>
                </a>
                {s.Doing&&status==='Connected'&&<small className="doing" title={s.Doing}>{s.Doing}</small>}
                {checkoutBySession.has(s.ID)&&<a className="rowbranch" title={checkoutBySession.get(s.ID)?.repo+' · '+checkoutBySession.get(s.ID)?.branch} href={repositoryURL(checkoutBySession.get(s.ID)!.id)}>{checkoutBySession.get(s.ID)?.branch}</a>}
              </td>
              <td>
                <Badge s={s.State} rule={s.Rule} />{why(s)&&<small className="why" title={why(s)![1]}>{why(s)![0]}</small>}<small className="read">{read(s,t)}</small>
              </td>
              <td title={runs(s,t).map(([k,v,from])=>k+': '+v+(from?' ('+from+')':'')).join('\n')}>
                {s.Usage.Model||'—'}{(s.Usage.Model||s.Usage.Effort)&&<small className="read">{s.Usage.Effort?'reasoning '+s.Usage.Effort:'reasoning unknown'}{s.Usage.ModelAt?' · '+age(s.Usage.ModelAt,t)+' old':''}</small>}
              </td>
              <td>{age(s.Since, t)}</td>
              <td>
                <Meter s={s} />{!!s.Usage.At&&<small className="read">{age(s.Usage.At,t)} old</small>}
              </td>
              <td>{age(s.Activity, t)}</td>
              <td className={mailCell} title={s.Mail?undefined:noMail}>{s.Mail ? s.Mail.Unread + s.Mail.Pending : 'unknown'}</td>
            </tr>)}</tbody>
          </table>
          {list.length>rowLimit&&<button type="button" className="morerows" onClick={()=>{added.current=rowLimit;setDrawn({listed,rows:rowLimit+PAGE})}}>Show {Math.min(PAGE,list.length-rowLimit)} more · {list.length-rowLimit} not shown</button>}
        </div> : !focus&&health.split&&health.collectors===0&&!sessions.length&&!query&&filter==='all'&&cli==='All harnesses' ? null /* the panel above already says to connect a machine */ : <section className="empty">
          <img src="/brand/searching.webp" alt="" />
          <h2>{status !== 'Connected' ? 'Loading…' : !sessions.length ? (health.devices==='amber' ? 'Loading…' : 'Waiting for the first session') : focus && !attention.length ? 'No sessions need attention' : 'No matching sessions'}</h2>{!sessions.length&&<p><a href={health.split&&health.collectors===0?'/connect':'/start'}>{health.split&&health.collectors===0?'Connect your first machine →':'Connect your first session →'}</a></p>}{/* a search alone has its own Clear search above */(filter !== 'all' || cli !== 'All harnesses') && <button onClick={reset}>Clear filters</button>}</section>}</>}</div>
    </main>
  </div>;
}
function SessionView({ d, doing, t, checkout }: {
  doing?: string;
  checkout:React.ReactNode;
  d: Detail;
  t: number;
}) {
  // A row is known by what it records, not where it stands: a new transition must not take over an opened one.
  const seen = new Map<string, number>();
  const history = (d.History || []).map(h => {
    const id = [h.At, h.State, h.Rule, h.Hash].join(' '), n = (seen.get(id) || 0) + 1;
    seen.set(id, n);
    return <div className="transition" key={id + ' ' + n}>
      <time>{clock(h.At)}</time>
      <Badge s={h.State} rule={h.Rule} />
      <span>{reasons[h.Rule]||stateName(h.State,h.Rule)}</span><details><summary>Evidence</summary><code>{h.Rule} · {h.Hash||'—'}</code></details>
    </div>;
  }).reverse();
  const s = d.Session, points = d.Points || []; const max = Math.max(1, s.Window, ...points.map(p => p.Tokens)), first = points[0]?.At || 0, last = points.at(-1)?.At || first; return <>
    <div className="detailmeta">
      <Badge s={s.State} rule={s.Rule} />{s.CLI} · {s.Host}</div>
    <section className={"diagnosis "+band(s.State)}><div><h2>{s.Rule==='context.threshold' && s.Window>0 ? Math.round(100*s.Usage.Tokens/s.Window)+'% of the context window is in use.' : s.Rule==='quota.agy' && s.Resets ? 'Quota used up; it returns '+new Date(s.Resets*1000).toLocaleString()+'.' : why(s)?.[0] || reasons[s.Rule] || names[s.State]}</h2>{advice[s.State] && <p>{advice[s.State]}</p>}{why(s) && <p>{why(s)![1]}</p>}<p><small>Read from: {read(s,t)}{isParked(s.State,s.Rule)?' · context empty':s.Usage.At?' · context from the transcript, '+age(s.Usage.At,t)+' old':' · context unknown'}{s.Mail?'':' · messages not checked'}</small></p><details><summary>Evidence</summary><p><small>Rule <code>{s.Rule||'none'}</code> · last screen fingerprint <code>{s.Hash||'none'}</code></small></p></details></div><Fingerprint size={32} aria-hidden="true"/></section>
    {doing && <section className="panel setting"><h2>What it is doing</h2><p>{doing}</p></section>}
    <section className="panel setting"><h2>What it runs</h2>{runs(s,t).filter(([,v])=>v!=='unknown').map(([k,v,from])=><p key={k}>{k} · <strong>{v}</strong>{from&&<small> · {from}</small>}</p>)}{runs(s,t).some(([,v])=>v==='unknown')&&<p><small>Unknown: {runs(s,t).filter(([,v])=>v==='unknown').map(([k])=>k.toLowerCase()).join(', ')}.</small></p>}</section>
    {checkout}<div className="stats">{[['Time in state', age(s.Since, t)], ['Context', s.Usage.At || isParked(s.State,s.Rule) ? tokens(s.Usage.Tokens) : 'unknown'], ['Unread messages', s.Mail?.Unread ?? 'unknown'], ['Pending messages', s.Mail?.Pending ?? 'unknown']].filter(([k])=>k!=='Context'||!(s.Window>0&&s.Usage.At>0)/* the chart below says it */).map(([k, v]) => <section key={k}>
      <small>{k}</small>
      <strong>{v}</strong>
    </section>)}</div>
    <section className="panel setting">
      <div className="charthead"><h2>Context usage</h2>{s.Window>0 && s.Usage.At>0 && <span>{tokens(s.Usage.Tokens)} / {tokens(s.Window)} tokens</span>}</div>{points.length > 1 ? <>
        <svg className="chart" viewBox="0 0 600 100" preserveAspectRatio="none" role="img" aria-label="Context tokens by observation time">
          <path d="M0 25H600 M0 50H600 M0 75H600" stroke="var(--line)" fill="none" />
          <polyline points={points.map(p => ((p.At - first) / Math.max(1, last - first) * 600) + ',' + (97 - 94 * p.Tokens / max)).join(' ')} fill="none" stroke="var(--teal)" strokeWidth="3" vectorEffect="non-scaling-stroke" />
        </svg>
        <p>{clock(first)} – {clock(last)} · scale 0–{tokens(max)} tokens</p>
      </> : <p>Waiting for more usage samples.</p>}</section>
    {(!!s.ProcessCount || !!s.Usage.Latency || !!s.Mail?.Oldest) && <section className="panel setting">
      <h2>Latest observation</h2>{!!s.ProcessCount && <p>{s.ProcessCount} processes in the pane tree · {((s.CPUTimeMS || 0) / 1000).toFixed(1)} s of accumulated CPU time</p>}<p>{s.Usage.Latency ? `Last measured turn · ${(s.Usage.Latency / 1000).toFixed(1)} s` : "Turn latency unavailable"} · {s.Mail?.Oldest ? `Oldest unanswered message · ${age(s.Mail.Oldest, t)}` : "Message age unavailable"}</p>
    </section>}
    <section className="panel setting">
      <h2>Status history</h2>{history.slice(0, 10)}
      {history.length > 10 && <details><summary>Show {history.length - 10} older transitions</summary>{history.slice(10)}</details>}</section>
  </>;
}
