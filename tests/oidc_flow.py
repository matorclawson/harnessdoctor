"""Exercise the HTTPS authorization boundary. No packets leave loopback."""
from pathlib import Path
import os,subprocess as sp,tempfile,json,ssl,http.client,urllib.parse
exe=Path(os.environ['HD']).resolve()
with tempfile.TemporaryDirectory() as d:
 root=Path(d)
 sp.run(['openssl','req','-new','-x509','-newkey','rsa:2048','-nodes','-days','1','-subj','/CN=localhost','-addext','subjectAltName=IP:127.0.0.1','-keyout','key.pem','-out','cert.pem'],cwd=d,check=True,stderr=sp.DEVNULL)
 port=31957
 base=[exe,'server','--demo','--port',str(port),'--owner','owner','--tls-cert','cert.pem','--tls-key','key.pem']
 def send(path,host=None,body=None):
  c=http.client.HTTPSConnection('127.0.0.1',port,context=ssl.create_default_context(cafile=d+'/cert.pem'),timeout=4)
  headers={'Host':host or '127.0.0.1:'+str(port)}
  if body:headers.update({'Content-Type':'application/json','X-HD-Action':'1'})
  c.request('POST' if body else 'GET',path,body=json.dumps(body) if body else None,headers=headers)
  r=c.getresponse();r.read();c.close();return r
 p=sp.Popen(base,cwd=d,stderr=sp.PIPE)
 try:
  code=p.stderr.readline().decode().split()[-1]
  assert p.stderr.readline().startswith(b'https:')
  assert send('/api/owner/setup',body=dict(code=code,user='local',password='fixture-only-password')).status==204
 finally:p.terminate();p.wait()
 issuer='https://pass.zeo.ac'
 name='monitor.example.test:31957'
 profile=dict(issuer=issuer,client_id='fixture',subject='fixture-subject',authorization_endpoint=issuer+'/authorize',token_endpoint=issuer+'/token',jwks_uri=issuer+'/keys',reset=issuer+'/reset',redirect_uri='https://'+name+'/login/callback')
 (root/'profile').write_text(json.dumps(profile))
 cmd=base+['--allow-host',name,'--oidc','profile']
 p=sp.Popen(cmd,cwd=d,stderr=sp.PIPE)
 try:
  line=p.stderr.readline();assert line.startswith(b'https:'),line
  assert send('/login').status==403
  assert send('/login/reset',name).getheader('location')==issuer+'/reset'
  start=send('/login/openpassword',name)
  url=urllib.parse.urlparse(start.getheader('location'))
  assert url.netloc=='pass.zeo.ac'
  q=urllib.parse.parse_qs(url.query)
  assert q['code_challenge_method']==['S256'] and q['state'] and q['nonce']
  assert send('/login/callback?state=wrong&code=invalid',name).status==401
  assert send('/api/owner/login',name,dict(user='local',password='fixture-only-password')).status==403
 finally:p.terminate();p.wait()
 profile['jwks_uri']='https://bad.example.test/keys'
 (root/'profile').write_text(json.dumps(profile))
 assert sp.run(cmd,cwd=d,capture_output=True,timeout=4).returncode!=0
 print('Pinned host, TLS, reset redirect, PKCE request, callback state, local-login isolation and foreign issuer rejection passed')
