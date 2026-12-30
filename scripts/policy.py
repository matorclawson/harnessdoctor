"""No builds, installation or network. Inspect all first-party shipping sources."""
from pathlib import Path
import subprocess,json,re,sys,os
root=Path(__file__).resolve().parents[1]
data=json.loads(subprocess.check_output(['cargo','metadata','--locked','--offline','--no-deps','--format-version','1'],cwd=root/'rust'))
bins=[t['name'] for p in data['packages'] for t in p['targets'] if 'bin' in t['kind']]
if bins!=['harnessdoctor']:sys.exit('unexpected CLI targets '+str(bins))
forbidden=re.compile(r'org\.zeroemployee\.|ac\.zeo\.zeocouncil|org\.openpassword\.|ZeoRuntime|/usr/local/bin/|/Users/Shared/zeo/|\.local/bin/|/tmp/|/etc/(?!ac\.zeo/|systemd/system)[a-zA-Z]+/|\.config/(?!ac\.zeo/|systemd/)[a-zA-Z]+/|\bcargo run\b|\bgo run\b|\bapt(-get)? install\b')
errors=[]
req=json.loads((root/'deployment/requirements.json').read_text())
if req['entrypoints']!=bins or req['product']!='ac.zeo.harnessdoctor' or req['activation']!='blocked':
 errors.append('unexpected deployment scope')
for directory,dirs,files in os.walk(root):
 base=Path(directory).relative_to(root)
 dirs[:]=[d for d in dirs if (base/d).as_posix() not in ['.git','rust/target','web/node_modules','web/out','web/.next'] and d!='__pycache__']
 for name in files:
  p=root/base/name
  if p==Path(__file__).resolve():continue
  if p.suffix=='.go' or name in ('go.mod','go.sum'):errors.append(str(base/name))
  if 'bin' in base.parts and (name!='harnessdoctor' or base!=Path('bin')):errors.append(str(base/name))
  if p.suffix in ['.bak','.old','.debug'] or '.before-' in name:errors.append(str(base/name))
  if p.suffix in ['.plist','.service'] and p.stem not in req['services']:errors.append(str(base/name))
  if base.parts[:1] in [('vendor',),('contracts',)] or 'tests' in base.parts:continue
  if name!='Makefile' and p.suffix not in ['.rs','.ts','.tsx','.py','.sh','.mjs','.js','.yml','.yaml','.json','.plist','.service','.toml']:continue
  for i,line in enumerate(p.read_text().splitlines(),1):
   if forbidden.search(line):errors.append(f'{base/name} line {i}')
if errors:sys.exit('\n'.join(errors))
print('Policy scan passed. One Cargo binary and no flagged install targets.')
