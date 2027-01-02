import {mkdtempSync,writeFileSync,readFileSync,rmSync,existsSync} from 'node:fs'
import {execFileSync,spawn} from 'node:child_process'
import {tmpdir} from 'node:os'
import {resolve} from 'node:path'
import {setTimeout as sleep} from 'node:timers/promises'
import {once} from 'node:events'
import assert from 'node:assert/strict'
const dir=mkdtempSync(tmpdir()+'/relay-'), bin=resolve(process.env.HD||'bin/harnessdoctor')
const opts={cwd:dir},port=20000+process.pid%10000
const pub=k=>execFileSync(bin,['keygen','--key',k],opts).toString().trim()
const jobs=new Set()
const base=JSON.parse(readFileSync('config/example.json'))
const start=(cmd,cfg,history)=>{
 const child=spawn(bin,[cmd,'--config',cfg,'--history',history,'--interval-ms','250','--port',String(port+1)],opts)
 child.stderr.on('data',d=>process.stdout.write(d))
 jobs.add(child);return child
}
async function stop(child){child.kill();await once(child,'exit');jobs.delete(child)}
const status=async()=> (await fetch('http://127.0.0.1:'+(port+1)+'/api/sessions')).json()
async function until(fn){for(let i=0;i<150;i++){try{if(await fn())return}catch{}await sleep(100)}throw Error('timed out')}
try{
 const serverKey=pub('server.key'),clientKey=pub('client.key')
 pub('rogue.key')
 writeFileSync(dir+'/server',JSON.stringify({...base,sessions:[],receiver:{port,keyFile:'server.key',folder:'inbox',collectors:{mac:clientKey}}}))
 const config=(name,k)=>writeFileSync(dir+'/'+name,JSON.stringify({...base,relay:{port,keyFile:k,serverKey,outbox:name+'.pending'}}))
 config('client','client.key');config('rogue','rogue.key')
 let host=start('serve','server','host.history')
 await until(async()=> (await status()).sessions.length===0)
 const rogue=start('collector','rogue','rogue.history')
 await until(()=>existsSync(dir+'/rogue.pending/journal.v1') && readFileSync(dir+'/rogue.pending/journal.v1').length>8)
 await sleep(500)
 assert.equal((await status()).sessions.length,0)
 await stop(rogue)
 const sender=start('collector','client','client.history')
 await until(async()=> (await status()).sessions[0]?.ID==='mac:api-refactor')
 const before=(await status()).sessions[0].At
 await stop(host)
 await sleep(1400)
 assert.ok(readFileSync(dir+'/client.pending/journal.v1').subarray(0,8).toString()==='DOST0002')
 host=start('serve','server','host.history')
 await until(async()=> (await status()).sessions[0]?.State==='unknown')
 await stop(sender)
 assert.equal((await status()).sessions[0].Host,'mac')
 console.log('Signed relay, untrusted key refusal, outage and restart passed')
}finally{for(const child of jobs)child.kill();rmSync(dir,{recursive:true,force:true})}
