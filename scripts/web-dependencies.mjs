// Check every resolved package against the build host's registry publication receipt.
import {readFileSync} from 'node:fs';
const read=name=>readFileSync('web/'+name,'utf8');
const lock=JSON.parse(read('package-lock.json')).packages;
const published=new Map(read('lock-audit.tsv').trim().split('\n').map(row=>{
 const [name,version,stamp]=row.split('\t');return [name+'@'+version,Date.parse(stamp)];
}));
const cutoff=Date.now()-14*86400_000;
let count=0;
for(const [path,p] of Object.entries(lock)){
 if(!path)continue;
 const name=p.name??path.split('node_modules/').at(-1);
 const at=published.get(name+'@'+p.version);
 if(!Number.isFinite(at)||at>cutoff||p.hasInstallScript)throw Error('Check age or lifecycle scripts for '+path);
 if(!p.integrity?.startsWith('sha512-')){
  const parent=path.slice(0,path.lastIndexOf('/node_modules/'));
  if(!p.inBundle||!lock[parent]?.integrity?.startsWith('sha512-'))throw Error('Missing package integrity for '+path);
 }
 count++;
}
console.log('Verified age and integrity coverage for '+count+' locked packages.');
