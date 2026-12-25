import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_PACKAGE || 'playwright');
const options = {args: ['--no-sandbox']};
if(process.env.CHROME_BIN) options.executablePath=process.env.CHROME_BIN;
const browser=await chromium.launch(options);
try {
  const page=await browser.newPage({viewport:{width:1350,height:900}});
  const errors=[];
  // Worktree rows sit in collapsed <details>; open them the way a person would.
  const openRows=async()=>{const closed=page.locator('details:not([open])>summary');while(await closed.count())await closed.first().click()};
  page.on('pageerror',e=>errors.push(e.message));
  await page.goto(process.env.DOCTOR_URL || 'http://127.0.0.1:8812');
  await page.getByText('24 sessions',{exact:true}).waitFor();
  await page.getByRole('link',{name:/Context heavy/}).last().click();
  await page.getByRole('heading',{name:/% of the context window is in use/}).waitFor();
  await page.getByRole('link',{name:'Sessions',exact:true}).last().click();
  await page.getByText('24 sessions',{exact:true}).waitFor();
  await page.getByRole('button',{name:/^Needs attention/}).click();
  if(await page.locator('tbody tr').count()!==6)throw Error('attention count');
  await page.locator('tbody a').first().click();
  await page.getByText('Status history').waitFor();
  await page.getByRole('link',{name:'Settings',exact:true}).click();
  await page.getByRole('button',{name:'Dark',exact:true}).click();
  await page.reload();
  await page.waitForFunction(()=>document.documentElement.dataset.zeoTheme==='dark');
  await page.setViewportSize({width:390,height:844});
  await page.getByRole('button',{name:'Open navigation'}).click();
  await page.getByRole('link',{name:'Sessions',exact:true}).click();
  await page.getByText('24 sessions',{exact:true}).waitFor();
  if(!await page.evaluate(()=>document.documentElement.scrollWidth===innerWidth))throw Error('mobile overflow');
  await page.getByPlaceholder('Search sessions…').fill('no-such-seat');
  await page.getByText('No matching sessions').waitFor();
  await page.getByRole('button',{name:'Clear search'}).click();
  await page.getByRole('button',{name:'Search',exact:true}).click();
  const results=page.getByRole('dialog').getByRole('listbox');
  const selected=results.getByRole('option',{selected:true});
  await selected.first().waitFor();
  const first=await selected.getAttribute('id');
  const resultCount=await results.getByRole('option').count();
  for(let i=1;i<resultCount;i++)await page.keyboard.press('ArrowDown');
  const last=await selected.evaluate(row=>({bottom:row.getBoundingClientRect().bottom, listBottom:row.parentElement.getBoundingClientRect().bottom, scrollTop:row.parentElement.scrollTop}));
  if(last.scrollTop===0||last.bottom>last.listBottom+1)throw Error('last palette result is outside the scroll viewport');
  await page.keyboard.press('ArrowDown');
  const wrapped=await selected.evaluate(row=>({id:row.id,top:row.getBoundingClientRect().top,listTop:row.parentElement.getBoundingClientRect().top}));
  if(wrapped.id!==first||wrapped.top<wrapped.listTop-1)throw Error('palette wrap did not reveal the first result');
  await page.keyboard.press('Escape');
  await page.getByRole('button',{name:'Open navigation'}).click();
  await page.getByRole('link',{name:'Repositories',exact:true}).click();
  await page.getByRole('heading',{name:'Repositories',exact:true}).waitFor();
  await page.locator('.repotable button.expand').first().click();
  await page.getByRole('link',{name:/Repository page/}).first().click();
  await page.getByRole('heading',{name:'GitHub activity'}).waitFor();
  if(!await page.evaluate(()=>document.documentElement.scrollWidth===innerWidth))throw Error('repository mobile overflow');
  await openRows();
  await page.locator('.workrow a[href^="/sessions/"]').first().click();
  await page.getByRole('heading',{name:'Current checkout'}).waitFor();
  await page.locator('.repohead a').first().click();
  await page.getByRole('heading',{name:'Seats and worktrees'}).waitFor();
  const origin=new URL(page.url()).origin;
  const repoURL=page.url();
  if(!repoURL.startsWith(origin+'/repositories/example/'))throw Error(repoURL);
  await page.evaluate(()=>{window.documentVisit='original'});
  await openRows();
  await page.locator('.workrow a[href*="/worktrees/"]').first().click();
  await page.getByRole('heading',{name:'Worktree activity'}).waitFor();
  if(await page.evaluate(()=>window.documentVisit))throw Error('navigation reused the same document');
  const worktreeURL=page.url();
  await page.reload();await page.getByRole('heading',{name:'Worktree activity'}).waitFor();
  await page.goBack();await page.getByRole('heading',{name:'Seats and worktrees'}).waitFor();
  if(page.url()!==repoURL)throw Error('back lost repository permalink');
  await page.goForward();await page.getByRole('heading',{name:'Worktree activity'}).waitFor();
  if(page.url()!==worktreeURL)throw Error('forward lost worktree permalink');
  const independent=await browser.newPage();
  await independent.goto(worktreeURL);await independent.getByRole('heading',{name:'Worktree activity'}).waitFor();await independent.close();
  await page.goto(origin+'/sessions?q=checkout-flow&harness=Codex');
  await page.getByPlaceholder('Search sessions…').waitFor();
  if(await page.getByPlaceholder('Search sessions…').inputValue()!=='checkout-flow'||await page.locator('tbody tr').count()!==1)throw Error('filter restore');
  const repoName=new URL(repoURL).pathname.slice('/repositories/'.length);
  await page.goto(origin+'/#repository/'+encodeURIComponent(repoName));await page.waitForURL(repoURL);
  const plain=await browser.newContext({javaScriptEnabled:false});
  const direct=await plain.newPage();
  for(const [path,heading] of [['/start','Get started'],['/sessions','Sessions'],['/settings','Settings'],['/repositories','Repositories'],['/sessions/api-refactor','api-refactor'],[new URL(repoURL).pathname,repoName],[new URL(worktreeURL).pathname,null]]){
    const res=await direct.goto(origin+path);
    if(res.status()!==200||await direct.locator('h1').count()!==1)throw Error('missing HTML '+path);
    if(heading&&await direct.locator('h1').textContent()!==heading)throw Error('wrong HTML '+path);
    if(path==='/sessions/api-refactor'){const d=JSON.parse(await direct.locator('#hd-data').textContent());if(!d.detail.History.length||!d.detail.Points.length)throw Error('missing session history in initial HTML')}
    if(path.includes('/worktrees/')&&!await direct.getByRole('heading',{name:'Checkout commit'}).count())throw Error('missing checkout HTML');
  }
  for(const path of ['/unrecognized','/sessions/no-such-session','/repositories/example/missing','/repositories/example/storefront/worktrees/missing','/session-detail','/api/no-such-resource']){
    if((await direct.goto(origin+path)).status()!==404)throw Error('missing 404 '+path);
  }
  await page.goto(origin+'/start');
  await page.getByText('harnessdoctor register --harness none',{exact:true}).waitFor();
  if(!await page.evaluate(()=>document.documentElement.scrollWidth===innerWidth))throw Error('onboarding mobile overflow');
  if(process.env.SCREENSHOT_DIR){
    await page.setViewportSize({width:1440,height:1000});
    await page.screenshot({path:process.env.SCREENSHOT_DIR+'/harnessdoctor-get-started.png',fullPage:true});
    await page.goto(origin+'/sessions');
    await page.getByText('24 sessions',{exact:true}).waitFor();
    await page.screenshot({path:process.env.SCREENSHOT_DIR+'/harnessdoctor-sessions.png',fullPage:true});
  }
  await plain.close();
  if(errors.length)throw Error(errors.join(','));
  console.log('PASS HTML direct loads with JavaScript disabled, full document navigation, reload, Back/Forward, filters, old bookmarks, HTTP 404s; desktop, six sessions needing attention, detail, appearance persistence, 390px mobile navigation, overflow, search, reset, keyboard palette scrolling and wrap, repository overview, worktree → session → repository navigation and browser errors');
} finally { await browser.close() }
