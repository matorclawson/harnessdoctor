"""The complete retained sequence must survive the conversion, including repeated states."""
from pathlib import Path
import os,base64,struct,subprocess as sp,tempfile,json,urllib.request
exe=Path(os.environ['HD']).resolve()
fixture=Path(__file__).with_name('legacy.v1').resolve()
def crc(b):
 c=0xffffffff
 for x in b:
  c^=x
  for _ in range(8):c=(c>>1)^((c&1)*0x82f63b78)
 return c^0xffffffff
def frame(topic,offset,key,value):
 rec=dict(Topic=topic,Number=0,Key=key,Offset=offset,Value=base64.b64encode(json.dumps(value).encode()).decode())
 b=json.dumps(dict(Record=rec)).encode()
 h=b'DOST0002'+struct.pack('>II',len(b),crc(b))
 return h+struct.pack('>I',crc(h))+b
with tempfile.TemporaryDirectory() as d:
 os.chdir(d)
 def run(path,dest,ok=True):
  r=sp.run([exe,'storage','import-go','--from',path,'--history',dest],capture_output=True,text=True)
  assert (r.returncode==0)==ok,r
  if ok:return json.loads(r.stdout)
 assert run(fixture,'go')['observations']==4
 run(fixture,'go',False)
 src=b''.join(frame('seat-observations',i+100,'seat',dict(At=1700000000+i,ID='seat',State='working',Doing='private',ConfigEmail='private',Usage=dict(Tokens=i,Raw='private'))) for i in range(620))
 src+=frame('repository-observations',41,'workspace',dict(Board=dict(Version=9,History=[dict(At=1700000001,Repo='r',RepoID='r',Detail='Changed')])))
 Path('journal').write_bytes(src[:-1])
 run('journal','new',False)
 assert not Path('new').exists()
 Path('journal').write_bytes(src)
 result=run('journal','new')
 assert result['legacyStart']==100 and result['observations']==620 and result['repositoryChanges']==1
 assert Path('journal').read_bytes()==src
 p=sp.Popen([exe,'server','--port','32369','--history','new'],stderr=sp.PIPE,text=True)
 try:
  line=p.stderr.readline()
  assert line.startswith('http'),line
  offset=0
  while offset<620:
   reply=json.load(urllib.request.urlopen('http://127.0.0.1:32369/api/watch?cursor='+str(offset),timeout=4))
   assert reply['changes']
   for row in reply['changes']:
    if offset==620:break
    assert 'private' not in str(row) and row['Usage']['Tokens']==offset
    assert row['At']==1700000000+offset and row['ID']=='seat'
    offset+=1
 finally:p.kill();p.wait()
 print('PASS Go fixture, torn frame refusal, no overwrite, 620 ordered observations from offset 100, repository history and native reopen')
