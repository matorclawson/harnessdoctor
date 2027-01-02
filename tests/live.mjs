import {mkdtempSync,writeFileSync,readFileSync,rmSync} from 'node:fs'
import {spawn,spawnSync,execFileSync} from 'node:child_process'
import {tmpdir} from 'node:os'
import {resolve} from 'node:path'
import {once} from 'node:events'
import {createInterface} from 'node:readline'
import {setTimeout as sleep} from 'node:timers/promises'
import assert from 'node:assert/strict'
const dir=mkdtempSync(tmpdir()+'/hd-test-'), bin=resolve(process.env.HD||'bin/harnessdoctor')
const env={...process.env,PATH:dir+':'+process.env.PATH,ROOT:dir}
const run=(...args)=>JSON.parse(execFileSync(bin,args,{env,cwd:dir}))
const git=(...args)=>execFileSync('git',args,{cwd:dir,env})
const port=String(15000+process.pid%30000), base='http://127.0.0.1:'+port
let child
const start=async()=>{
 child=spawn(bin,['serve','--config','cfg','--history','history','--port',port,'--interval-ms','250'],{cwd:dir,env})
 const lines=createInterface({input:child.stderr,crlfDelay:Infinity})
 try {
  const [line]=await once(lines,'line',{signal:AbortSignal.timeout(10000)})
  assert.ok(line.startsWith(base+'/'),line)
 } finally { lines.close(); child.stderr.resume() }
}
const stop=async()=>{child.kill();await once(child,'exit');child=null}
const snapshot=async path=>(await fetch(base+path,{signal:AbortSignal.timeout(5000)})).json()
try{
 git('init','-q','-b','main')
 git('-c','user.email=test@example.org','-c','user.name=Fixture','commit','--allow-empty','-qm','initial')
 git('worktree','add','-q','-b','feature',dir+'/tree')
 writeFileSync(dir+'/tree/file','change')
 writeFileSync(dir+'/screen','PRIVATE-CONTENT\nWould you like to run this command?\n')
 writeFileSync(dir+'/tmux',`#!/bin/sh
case "$1" in
list-panes) printf '%%3\\t0\\t987654\\t0\\t1\\t23.12\\tfixture\\t%s/tree/src\\n' "$ROOT";;
display-message) echo "$3"; cat "$ROOT/screen";;
capture-pane) cat "$ROOT/screen";;
*) exit 1;;
esac
`,{mode:0o700})
 const reg=['register','--config','cfg','--id','alpha','--pane','%3','--harness','none']
 assert.equal(run(...reg).state,'registered')
 assert.equal(run(...reg).state,'already_registered')
 assert.equal(spawnSync(bin,[...reg.slice(0,4),'beta',...reg.slice(5)],{cwd:dir,env}).status,1)
 const cfg=JSON.parse(readFileSync(dir+'/cfg'))
 cfg.repositories=[dir];cfg.checkFiles=true
 writeFileSync(dir+'/cfg',JSON.stringify(cfg))
 assert.equal(run('once','--config','cfg').repositories.length,0)
 run('repositories','on','--config','cfg')
 cfg.scanRepositories=true
 const b=run('once','--config','cfg')
 assert.equal(b.sessions[0].State,'waiting-for-approval',JSON.stringify(b))
 assert.equal(b.sessions[0].Branch,'feature')
 assert.equal(b.repositories[0].trees.length,2)
 assert.ok(!JSON.stringify(b).includes('PRIVATE-CONTENT'))
 assert.ok(!JSON.stringify(b).includes(dir))
 assert.equal(b.repositories[0].trees[0].changed,null)
 run('repositories','check','--config','cfg')
 assert.equal(spawnSync(bin,['repositories','check','--config','cfg'],{env,cwd:dir}).status,1)
 assert.ok(run('once','--config','cfg').repositories[0].trees[0].changed>0)
 await start()
 const stream=await fetch(base+'/api/stream')
 const reader=stream.body.pipeThrough(new TextDecoderStream()).getReader()
 let buf=''
 async function next(){
 while(!buf.includes('\n\n'))buf+=(await reader.read()).value
 const n=buf.indexOf('\n\n'), frame=buf.slice(0,n);buf=buf.slice(n+2)
 return JSON.parse(frame.split('data: ')[1])
 }
 let frame=await next();while(!frame.changes.length)frame=await next()
 assert.equal(frame.changes[0].State,'waiting-for-approval')
 writeFileSync(dir+'/screen','Working…\n')
 const startTime=performance.now()
 for(let i=0;i<6;i++){frame=await next();if(frame.changes[0].State==='working')break}
 assert.equal(frame.changes[0].State,'working')
 console.log('Observed approval → working over SSE in',Math.round(performance.now()-startTime),'ms')
 await reader.cancel()
 assert.equal(frame.sessions,undefined)
 writeFileSync(dir+'/screen','Would you like to run this command?\n')
 const changed=await snapshot('/api/watch?cursor='+frame.cursor)
 assert.ok(changed.cursor>frame.cursor)
 assert.equal(run('status','--port',port,'--id','alpha').Session.ID,'alpha')
 for(const url of ['/sessions','/nav-icons.svg','/mark.svg','/fonts/instrument-sans-latin.woff2','/repositories','/settings','/attention'])assert.equal((await fetch(base+url)).status,200)
 assert.equal((await fetch(base+'/api/sessions',{method:'POST'})).status,405)
 assert.equal((await fetch(base+'/api/sessions/missing')).status,404)
 const resume=await fetch(base+'/api/stream?cursor=0',{headers:{'Last-Event-ID':String(frame.cursor)}})
 const rd=resume.body.pipeThrough(new TextDecoderStream()).getReader()
 const resumed=await rd.read();assert.ok(resumed.value.includes('waiting-for-approval'))
 await rd.cancel()
 const busy=await Promise.all(Array.from({length:80},()=>fetch(base+'/api/stream?cursor='+changed.cursor)))
 assert.equal((await fetch(base+'/api/health')).status,200)
 await Promise.all(busy.map(r=>r.body.cancel()))
 git('branch','trigger-test')
 let found=false
 for(let i=0;i<30;i++){await sleep(150);if((await snapshot('/api/repositories')).Repos.some(r=>r.Branches.some(b=>b.Name==='trigger-test'))){found=true;break}}
 assert.ok(found,'Git watcher missed branch')
 await stop()
 assert.ok(!readFileSync(dir+'/history/journal.v1','utf8').includes('PRIVATE-CONTENT'))
 await start()
 await sleep(550)
 const history=(await snapshot('/api/sessions/alpha')).History
 assert.ok(history.some(e=>e.State==='waiting-for-approval'))
 assert.ok(history.some(e=>e.State==='working'))
 writeFileSync(dir+'/cfg','{')
 // The next sweep reads the broken file. A loaded host can take more than one interval.
 let warned=false
 for(let i=0;i<100&&!warned;i++){await sleep(50);warned=(await snapshot('/api/sessions')).warnings.some(w=>w.includes('invalid'))}
 assert.ok(warned,'No warning for an invalid config')
 await stop()
 writeFileSync(dir+'/cfg',JSON.stringify(cfg))
 writeFileSync(dir+'/history/journal.v1','{}')
 assert.equal(spawnSync(bin,['serve','--config','cfg','--history','history','--port',port],{cwd:dir,env,timeout:1500}).status,1)
 console.log('Live integration passed')
}finally{if(child)child.kill();rmSync(dir,{recursive:true,force:true})}
