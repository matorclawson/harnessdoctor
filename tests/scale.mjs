// Exercise a real release binary with synthetic tmux.
import {mkdtempSync,writeFileSync,rmSync} from 'node:fs'
import {execFileSync} from 'node:child_process'
import {tmpdir} from 'node:os'
import {resolve} from 'node:path'
import assert from 'node:assert/strict'
const dir=mkdtempSync(tmpdir()+'/hd-scale-')
let board
try{
 const sessions=Array.from({length:1040},(_,i)=>({id:'session-'+i,cli:'none',host:'test',pane:'%'+i}))
 writeFileSync(dir+'/cfg',JSON.stringify({sessions,staleSeconds:300,alertSeconds:120,contextFraction:0.85,loopSamples:6}))
 writeFileSync(dir+'/list',sessions.map(({pane,id},i)=>[pane,0,900000+i,0,1,'1.1',id,'/src'].join('\t')).join('\n')+'\n')
 writeFileSync(dir+'/tmux',`#!/bin/sh
if [ "$1" = list-panes ]; then cat list; exit; fi
for arg in "$@"; do
case "$arg" in
*:*) echo "$arg"; echo 'Would you like to run a command?';;
esac
done
`,{mode:0o700})
 const data=execFileSync(resolve(process.env.HD||'bin/harnessdoctor'),['once','--config','cfg'],{cwd:dir,env:{...process.env,PATH:dir+':'+process.env.PATH},maxBuffer:16<<20})
 board=JSON.parse(data)
 assert.equal(board.sessions.length,1040)
 assert.equal(board.events.length,512)
 assert.ok(board.sessions.every(s=>s.State==='waiting-for-approval'))
 console.log('1040 simulated panes, one sweep',board.sampleMs,'ms, snapshot',data.length,'bytes')
}finally{rmSync(dir,{recursive:true,force:true})}
