"""Exercise a pinned, throwaway local certificate."""
from pathlib import Path
import subprocess as sp, ssl, tempfile, urllib.request, os, json, time
exe=Path(os.getenv('HD','bin/harnessdoctor')).resolve()
with tempfile.TemporaryDirectory() as d:
 sp.run(['openssl','req','-new','-x509','-newkey','rsa:2048','-nodes','-days','1','-subj','/CN=localhost','-addext','subjectAltName=IP:127.0.0.1','-keyout','key.pem','-out','cert.pem'],cwd=d,check=True,stderr=sp.DEVNULL)
 ctx=ssl.create_default_context(cafile=d+'/cert.pem')
 proc=sp.Popen([exe,'--demo','--port','31356','--tls-cert','cert.pem','--tls-key','key.pem'],cwd=d)
 try:
  for i in range(50):
   if proc.poll()!=None:raise RuntimeError('startup')
   try:
    with urllib.request.urlopen('https://127.0.0.1:31356/api/sessions',context=ctx,timeout=2) as page:
     assert len(json.load(page)['sessions'])==24
     print('Pinned TLS passed')
     break
   except OSError:
    if i==49:raise
    time.sleep(.1)
 finally:
  proc.terminate();proc.wait()
