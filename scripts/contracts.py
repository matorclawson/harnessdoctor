"""Check fixture inventory and report literal references without claiming execution."""
from pathlib import Path
import json,sys,hashlib
root=Path(__file__).resolve().parents[1]
files=sorted((root/'contracts/v1').rglob('*.json'))
if len(files)!=58:sys.exit('Expected 58 v1 contract files')
sources={p.relative_to(root):p.read_text() for p in (root/'rust/crates').rglob('*.rs')}
gaps=[]
print('contract\tsha256\tRust literal references (not proof of execution)')
for p in files:
 raw=p.read_bytes()
 if not isinstance(json.loads(raw),(dict,list)):sys.exit('Invalid root for '+p.name)
 refs=sorted(str(path) for path,text in sources.items() if p.name in text)
 if not refs:gaps.append(p.name)
 print(p.relative_to(root),hashlib.sha256(raw).hexdigest(),','.join(refs) or 'UNMAPPED',sep='\t')
if gaps and '--require-mapping' in sys.argv:sys.exit('Missing contract references '+', '.join(gaps))
