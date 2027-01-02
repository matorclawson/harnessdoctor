import os,subprocess as sp,pathlib,tempfile,json,hashlib,base64
from playwright.sync_api import sync_playwright
binary=pathlib.Path(os.getenv('HD','bin/harnessdoctor')).resolve()
with sync_playwright() as pw,tempfile.TemporaryDirectory() as td:
 b=pw.chromium.launch(executable_path=os.environ.get('CHROME'),args=['--no-sandbox','--disable-gpu'])
 root=pathlib.Path(td)
 password='local-test-sample-password'
 port=31322
 base='http://127.0.0.1:'+str(port)
 def test(legacy):
  cmd=[binary,'serve','--owner','owner.json','--port',str(port)]
  if legacy:
   (root/'owner.json').unlink()
   salt=os.urandom(16);h=hashlib.pbkdf2_hmac('sha256',password.encode(),salt,600000)
   (root/'owner-password.json').write_text(json.dumps(dict(User='admin',SetBy='recovery key',Epoch=7,Salt=base64.b64encode(salt).decode(),Hash=base64.b64encode(h).decode(),Iterations=600000)))
   (root/'collectors.json').write_text(json.dumps(dict(Claimed=100,PasswordEpoch=7,Devices={})))
   cmd+=['--legacy-owner',td]
  s=sp.Popen(cmd,cwd=td,stderr=sp.PIPE,text=True)
  try:
   if not legacy:code=s.stderr.readline().strip().split()[-1]
   assert s.stderr.readline().startswith('http:')
   p=b.new_page()
   p.set_default_timeout(5000)
   seen=[]
   p.on('response',lambda r:'/api/owner' in r.url and seen.append((r.status,r.url.rsplit('/',1)[-1])))
   assert p.request.get(base+'/api/sessions').status==401
   p.goto(base+'/sessions')
   if not legacy:p.locator('[name="code"]').fill(code)
   p.locator('[name="user"]').fill('admin')
   p.locator('[name="password"]').fill(password)
   p.locator('.credentials button').click()
   p.wait_for_url('**/sessions')
   assert p.request.get(base+'/api/sessions').status==200
   assert json.loads((root/'owner.json').read_text())['Kdf'].startswith('argon2id')
   flags=['--session-file',str(root/'session'),'--port',str(port)]
   login=sp.run([binary,'login','--user','admin',*flags],text=True,input=password+'\n',capture_output=True,check=True)
   assert password not in login.stdout+login.stderr and (root/'session').stat().st_mode&0o777==0o600
   assert (root/'session').read_text() not in (root/'owner.json').read_text()
   s.terminate();s.wait()
   s=sp.Popen(cmd,cwd=td,stderr=sp.PIPE,text=True)
   assert s.stderr.readline().startswith('http:')
   assert json.loads(sp.check_output([binary,'brief',*flags]))['sessions']==0
   assert json.loads(sp.check_output([binary,'logout',*flags]))['authenticated']==False
   assert not (root/'session').exists()
   print('CLI sign-in, private session, authenticated read and sign-out passed')
   p.goto(base+'/settings/updates')
   p.get_by_text('Verify staged release').click()
   p.get_by_text('No trusted signed candidate',exact=False).wait_for()
   p.goto(base+'/settings/security')
   # Hold /login until the ended stream has been answered, so a second redirect would overtake it.
   held=[]
   p.route('**/login',lambda r:held.append(r))
   late=[]
   p.on('request',lambda r:'/login?next=' in r.url and late.append(r.url))
   # Hold the first sign-out too: no second request may start, since its refusal would lift the guard.
   first=[]
   p.route('**/api/owner/logout*',lambda r:first.append(r))
   buttons=[p.get_by_role('button',name=n,exact=True) for n in ('Sign out everywhere','Sign out')]
   buttons[0].click()
   for again in buttons:again.click(force=True)
   p.wait_for_timeout(500)
   assert len(first)==1 and all(x.is_disabled() for x in buttons),len(first)
   with p.expect_response(lambda r:'/api/watch' in r.url and r.status==401,timeout=20000):
    first[0].continue_()
   p.wait_for_timeout(500)
   assert held and not late,(len(held),late)
   held[0].continue_()
   p.unroute('**/login')
   p.unroute('**/api/owner/logout*')
   try:p.wait_for_url('**/login')
   except Exception:
    # Seen once on ARM64: say what the page was doing.
    print('sign-out stuck at',p.url,'responses',seen,'alerts',p.get_by_role('alert').all_inner_texts(),flush=True)
    raise
   assert p.request.get(base+'/api/sessions').status==401
   p.goto(base+'/login/reset')
   p.get_by_text('Account recovery',exact=True).first.wait_for()
   p.close()
  finally:s.terminate();s.wait()
 test(False)
 test(True)
 print('Owner setup, restricted API, PBKDF2 upgrade, sign-out passed')
 b.close()
