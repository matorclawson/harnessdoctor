from playwright.sync_api import sync_playwright
import subprocess as sp,time,os,tempfile,pathlib
with sync_playwright() as pw,tempfile.TemporaryDirectory() as td:
 b=pw.chromium.launch(executable_path=os.environ.get('CHROME'),args=['--no-sandbox','--disable-gpu'])
 exe=pathlib.Path(os.getenv('HD','bin/harnessdoctor')).resolve()
 port=31564
 base=f'http://127.0.0.1:{port}'
 proc=sp.Popen([exe,'--demo','--port',str(port)],stderr=sp.PIPE,text=True,cwd=td)
 try:
  print(proc.stderr.readline())
  p=b.new_page(viewport={'width':1420,'height':1000})
  errors=[]
  p.on('pageerror',lambda e:errors.append(str(e)))
  p.on('console',lambda e:print('CONSOLE',e.text[:160]) if e.type=='error' else None)
  p.on('response',lambda r: print(r.status,r.url) if r.status>=400 else None)
  import hashlib
  for asset in ('greeting.webp','searching.webp'):
   r=p.request.get(base+'/brand/'+asset)
   assert r.ok and r.body()==pathlib.Path('web/public/brand/'+asset).read_bytes()
  for label,url in [('sessions','/sessions'),('attention','/attention'),('detail','/sessions/api-refactor'),('repositories','/repositories'),('repo','/repositories/example/storefront'),('worktree','/repositories/example/storefront/worktrees/f360a42d687718e2d958'),('about','/settings/about'),('start','/start'),('settings','/settings/general'),('security','/settings/security'),('updates','/settings/updates'),('devices','/devices')]:
   p.goto(base+url,wait_until='domcontentloaded')
   p.wait_for_selector('h1',timeout=4500)
   p.wait_for_timeout(300)
   print(url,p.locator('h1').first.inner_text(),errors[:1])
   if label=='repositories':
    p.locator('[data-scope=active]').click()
    assert 'scope=active' in p.url
    p.reload()
    p.wait_for_selector('[data-scope=active][aria-pressed=true]')
    p.locator('[data-scope=all]').click()

    p.keyboard.press('f')
    p.keyboard.type('no-repo-matches-this')
    p.locator('.nomatch').wait_for(timeout=3000)
    p.keyboard.press('Escape')
    p.get_by_label('Filter repositories').blur()
   if label=='about':p.get_by_text('sha256:'+hashlib.sha256(exe.read_bytes()).hexdigest()).wait_for(timeout=3000)
   if label=='sessions':
    p.keyboard.press('f')
    assert p.get_by_label('Filter sessions').evaluate('(el)=>el===document.activeElement')
    p.keyboard.type('api-refactor')
    assert p.locator('tbody tr').count()==1
    p.keyboard.press('Escape')
    p.locator('[data-kind=attention]').click()
    assert p.locator('tbody tr').count()==6
    p.get_by_text('Reset filters',exact=True).click()
    p.keyboard.press('Control+k');p.wait_for_selector('dialog[open]');p.keyboard.press('Escape')
    p.locator('.themetoggle').click()
    p.wait_for_selector('html[data-zeo-theme=dark]')
    p.screenshot(path=tempfile.gettempdir()+'/dark.png')
    p.locator('.themetoggle').click()
    p.wait_for_selector('html[data-zeo-theme=light]')
    assert p.locator('tbody tr').count()>=20
   p.screenshot(path=tempfile.gettempdir()+'/'+label+'.png')
  p.set_viewport_size({'width':390,'height':844})
  p.goto(base+'/sessions')
  p.wait_for_selector('h1')
  p.screenshot(path=tempfile.gettempdir()+'/phone.png')
  assert p.evaluate('document.body.scrollWidth')<=390
  assert not errors,errors
  n=b.new_page(java_script_enabled=False)
  n.goto(base+'/sessions');assert n.get_by_text('api-refactor').count()
  print('Browser smoke passed')
 finally:
  b.close();proc.terminate();proc.wait()
