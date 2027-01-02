// Exercise a real release binary with synthetic tmux.
import {mkdtempSync,readFileSync,writeFileSync,rmSync} from 'node:fs'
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
[ "$#" -le 72 ] || exit 77
if [ "$1" = source-file ]; then
  [ "$2" = - ] || exit 78
  while read -r cmd flag target opt arg; do
    case "$cmd" in
      display-message) [ "$flag" = -t ] && [ "$opt" = -p ] || exit 80; echo "$arg";;
      capture-pane) echo 'Would you like to run a command?';;
      *) exit 79;;
    esac
  done | tr -d "'"
  exit
fi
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

// A stalled batch must be visible and must not trigger 114 per-pane retries.
const stalled=mkdtempSync(tmpdir()+'/hd-stalled-')
try {
 const sessions=Array.from({length:114},(_,i)=>({id:'s'+i,cli:'none',host:'test',pane:'%'+i}))
 writeFileSync(stalled+'/cfg',JSON.stringify({sessions,staleSeconds:300,alertSeconds:120,contextFraction:.85,loopSamples:6}))
 writeFileSync(stalled+'/list',sessions.map(({pane,id},i)=>[pane,0,900000+i,0,1,'1.1',id,'/src'].join('\t')).join('\n')+'\n')
 writeFileSync(stalled+'/tmux',`#!/bin/sh
echo "$1" >> calls
if [ "$1" = list-panes ]; then cat list; exit; fi
exec sleep 5
`,{mode:0o700})
 const result=JSON.parse(execFileSync(resolve(process.env.HD||'bin/harnessdoctor'),['once','--config','cfg'],{cwd:stalled,env:{...process.env,PATH:stalled+':'+process.env.PATH},timeout:9000}))
 assert.ok(result.warnings.some(w=>w.includes('tmux.timeout')),JSON.stringify(result.warnings))
 assert.equal(readFileSync(stalled+'/calls','utf8').trim(),'list-panes\nsource-file')
 console.log('PASS bounded batch timeout and no per-pane retry storm')
}finally{rmSync(stalled,{recursive:true,force:true})}
