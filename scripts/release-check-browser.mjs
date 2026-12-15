import { createRequire } from 'node:module';
const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_PACKAGE || 'playwright');
const browser = await chromium.launch({executablePath:process.env.CHROME_BIN || undefined,args:['--no-sandbox','--disable-gpu']});
try {
 const page=await browser.newPage();
 await page.clock.install({time:new Date('2026-12-15T06:00:00Z')});
 let calls=0;
 await page.route('**/settings',async route=>{const res=await route.fetch();let html=await res.text();html=html.replace(/(<script type="application\/json" id="hd-data">)([\s\S]*?)(<\/script>)/,(_,a,b,c)=>{let j=JSON.parse(b);j.releaseCheckEnabled=true;return a+JSON.stringify(j)+c});await route.fulfill({response:res,body:html});});
 await page.route('**/api/release-check',async route=>{calls++;if(calls===1) await route.fulfill({json:{Available:true,Tag:'v1.2.3',CheckedAt:'2026-12-15T06:00:00Z',SucceededAt:'2026-12-15T06:00:00Z'}});else await route.fulfill({status:503,body:'offline'});});
 await page.goto((process.env.DOCTOR_URL || 'http://127.0.0.1:8812')+'/settings');
 await page.getByText(/Latest release v1.2.3/).waitFor();
 await page.clock.fastForward('05:00');
 await page.getByText(/Latest release check unavailable or out of date/).waitFor();
 if(!await page.getByText(/Last known v1.2.3/).count()||calls!==2) throw Error(`failure state calls=${calls}`);
 console.log('PASS fresh release, five-minute refresh failure and last-known state');
} finally {await browser.close()}
