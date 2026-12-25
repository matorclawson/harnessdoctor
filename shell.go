package main

import (
	"bytes"
	_ "embed"
	"html/template"
	"net/http"
	"strings"
)

// Server-rendered owner pages use the same shell and stylesheet as the web app.

//go:embed web/app/style.css
var appCSS string

//go:embed web/app/zeo-tokens.css
var tokenCSS string

// baseCSS stands in for the part of the app's Tailwind reset these pages need;
// without it buttons keep the browser's grey.
const baseCSS = `button{background:transparent;border:0}
`

const extraCSS = `
.setupdlg{width:min(44rem,92vw);border:1px solid var(--line);border-radius:9px;padding:18px 22px;background:var(--paper);color:var(--ink)}.setupdlg::backdrop{background:rgba(0,0,0,.4)}.setupdlg h3{margin:16px 0 4px;font-size:15px}
a.brand{color:inherit;text-decoration:none}
.runas{font-size:13px;font-weight:600;margin:12px 0 0}
.cmdblock{border:1px solid var(--line);border-radius:7px;overflow:hidden;margin:10px 0;background:var(--surface)}
.cmdblock .runas{margin:0;padding:7px 12px;background:var(--side);border-bottom:1px solid var(--line);font:600 12px var(--font-mono);color:var(--muted)}
.cmdblock .command{margin:0;border:0;border-radius:0;background:var(--surface);align-items:flex-start}
.cmdblock .command code{white-space:pre-wrap;overflow-wrap:anywhere;overflow-x:visible;font-size:13px;line-height:1.6}
.command mark{background:var(--workbg);color:var(--workfg);border-radius:3px;padding:0 2px}
.step{border-top:1px solid var(--line);margin-top:18px;padding-top:6px}
a.action{display:inline-block;text-decoration:none}
table.devices{width:100%;border-collapse:collapse;font-size:14px}
.devices th{text-align:left;font-weight:600;color:var(--muted);font-size:12px;padding:6px 8px}
.devices td{border-top:1px solid var(--line);padding:10px 8px;vertical-align:top}
.devices tr.note td{border-top:0;padding-top:0}
.state{display:inline-block;border-radius:7px;padding:2px 8px;background:var(--side)}
.state.good{background:var(--workbg);color:var(--workfg)}
.state.bad{background:var(--attbg);color:var(--attfg)}
.menu summary{cursor:pointer;list-style:none;padding:0 8px;font-weight:700}
.menu summary::-webkit-details-marker{display:none}
.menu div{margin-top:6px;font-size:13px;overflow-wrap:anywhere}
.inactive{margin-top:14px}.inactive>summary{cursor:pointer;color:var(--muted)}
.quietbar{display:flex;flex-wrap:wrap;gap:12px;align-items:center;margin-top:18px;font-size:13px}
.sr{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%)}
@media(max-width:700px){.devices thead{display:none}.devices,.devices tbody,.devices tr,.devices td{display:block;width:100%}.devices tr{border-top:1px solid var(--line);padding:8px 0}.devices tr.note{border-top:0}.devices td{border:0;padding:3px 0}.devices td[data-label]::before{content:attr(data-label) ": ";color:var(--muted);font-size:12px}}
.public{max-width:46rem;margin:0 auto;padding:24px 16px}
.steps{display:flex;flex-wrap:wrap;gap:8px;list-style:none;padding:0;counter-reset:step}
.steps li{counter-increment:step;border:1px solid var(--line);border-radius:7px;padding:6px 10px;color:var(--muted);font-size:13px}
.steps li:before{content:counter(step) ". "}
.steps li.done{background:var(--workbg);color:var(--workfg)}
.steps li.done:after{content:" ✓"}
.steps li.current{border-color:var(--teal);color:var(--ink);font-weight:650}
.steps li.failed{background:var(--attbg);color:var(--attfg)}
.bigcode{display:block;border:2px solid var(--line);border-radius:9px;background:var(--surface);padding:14px 18px;width:fit-content;max-width:100%;font:600 34px var(--font-mono);letter-spacing:.08em;margin:12px 0;overflow-wrap:anywhere}
.action{background:var(--ink);color:var(--paper);border:0;border-radius:7px;padding:9px 14px}
.action.quiet{background:var(--side);color:var(--ink);border:1px solid var(--line)}
input.code{display:block;width:100%;max-width:26rem;padding:10px;margin:8px 0;border:1px solid var(--line);border-radius:7px;background:var(--surface);color:var(--ink);font:18px var(--font-mono)}
.feed{list-style:none;padding:0;margin:0}
.feed li{display:flex;gap:12px;border-top:1px solid var(--line);padding:8px 0}
.feed time{font:11px var(--font-mono);color:var(--muted);white-space:nowrap}
.dot{display:inline-block;width:8px;height:8px;border-radius:50%;margin-left:auto;flex-shrink:0}
.dot.green{background:#508a68}.dot.amber{background:#d9922e}.dot.red{background:#c0392b}
.navlink span{overflow:hidden;text-overflow:ellipsis;min-width:0}
.navlink svg,.mobilehead img{flex:0 0 auto}
.dot{display:inline-block;width:8px;height:8px;border-radius:50%;margin-left:auto;flex-shrink:0}
.dot.green{background:#508a68}.dot.amber{background:#d9922e}.dot.red{background:#c0392b}
.alert{background:var(--attbg);color:var(--attfg);border-radius:7px;padding:10px 12px}
.scrim[hidden]{display:none}
.top svg{width:14px;height:14px}.sidefoot svg{width:17px;height:17px}.mobilehead svg{width:22px;height:22px}
.top svg,.sidefoot svg,.mobilehead svg,.navlink svg{fill:none;stroke:currentColor}
.public .brand{padding:0;margin-bottom:12px}.public .brand svg{width:32px;height:32px}
.public h1{margin-left:0}
.public p>a{text-decoration:underline;text-underline-offset:3px}
.mobilehead button{width:36px;height:36px;display:grid;place-items:center;padding:0;border:1px solid var(--line);border-radius:7px;background:var(--surface);color:var(--ink)}
@media(min-width:1024px){.steps{flex-wrap:nowrap;gap:6px}.steps li{flex:1 1 auto;white-space:nowrap;text-align:center;padding:6px;font-size:12px;line-height:1.3}}
@media(max-width:1023px){.steps{display:grid;grid-template-columns:repeat(auto-fit,minmax(150px,1fr))}}
.feed details{width:100%}.feed ol{list-style:none;margin:6px 0 0;padding:0}
.feed summary{cursor:pointer;display:flex;gap:12px;list-style:none}
.feed summary::-webkit-details-marker{display:none}
.feed summary::before{content:"▸";width:6px;flex:0 0 6px}
.feed details[open]>summary::before{content:"▾"}
.feed li.plain,.feed ol li{padding-left:18px}
.public:has(.signin){max-width:28rem}.signin{max-width:26rem}.signin label{display:block;margin:0 0 12px}
input.field{display:block;width:100%;padding:10px;margin-top:4px;border:1px solid var(--line);border-radius:7px;background:var(--surface);color:var(--ink);font:inherit}
`

// shellCSS is the app stylesheet without its build-time directives.
func shellCSS() string {
	var out strings.Builder
	out.WriteString(baseCSS)
	for _, sheet := range []string{tokenCSS, appCSS} {
		for _, line := range strings.Split(sheet, "\n") {
			if strings.HasPrefix(line, "@import") {
				continue
			}
			out.WriteString(line)
			out.WriteString("\n")
		}
	}
	return out.String() + extraCSS
}

type shellView struct {
	Title  string
	Chosen string
	Dot    string
	Badge  int
	// ShowStart keeps Get started in the side bar until a collector is connected.
	ShowStart bool
	Version   string
	Signed    bool
	Body      template.HTML
}

// publicFonts are the stylesheet's font files, named one by one.
var publicFonts = map[string]bool{"/fonts/space-grotesk-latin.woff2": true, "/fonts/source-serif-4-latin.woff2": true, "/fonts/jetbrains-mono-latin.woff2": true}

const liveScript = `<script>
(function(){
var live=document.getElementById('live');
var menu=document.getElementById('menu'),aside=document.getElementById('aside'),scrim=document.getElementById('scrim');
function drawer(on){aside.classList.toggle('open',on);scrim.hidden=!on}
if(menu){menu.onclick=function(){drawer(!aside.classList.contains('open'))};scrim.onclick=function(){drawer(false)}}
function tick(){var t=document.getElementById('timer');if(!t)return;var n=Math.floor(Date.now()/1000);var left=Number(t.dataset.expires)-n;t.textContent='Elapsed '+Math.max(0,n-Number(t.dataset.started))+' s'+(left>0?' · expires in '+Math.floor(left/60)+':'+String(left%60).padStart(2,'0'):' · expired')}
tick();setInterval(tick,1000);
document.querySelectorAll('[data-copy]').forEach(function(b){b.onclick=function(){navigator.clipboard.writeText(b.dataset.copy).then(function(){b.textContent='Copied'})}});
document.querySelectorAll('[data-dialog]').forEach(function(a){a.onclick=function(e){var d=document.getElementById(a.dataset.dialog);if(d&&d.showModal){e.preventDefault();d.showModal()}}});document.querySelectorAll('[data-close]').forEach(function(b){b.onclick=function(){document.getElementById(b.dataset.close).close()}});
var code=document.getElementById('setup-code');
function takeCode(){if(code&&location.hash){code.value=location.hash.slice(1);history.replaceState(null,'',location.pathname)}}
takeCode();
// A link pasted into a tab already on /setup changes only the fragment, so nothing reloads. Without a form, load one: the query makes it a new address and never resends a form.
if(location.pathname==='/setup'){addEventListener('hashchange',function(){if(code){takeCode()}else if(location.hash){location.replace('/setup?new'+location.hash)}})}
var auto=document.getElementById('auto');if(auto){auto.submit();return}
if(!live)return;
var source=new EventSource(live.dataset.stream);
source.onmessage=function(e){var d=JSON.parse(e.data);var f=document.getElementById('feed');if(f&&d.feed){var open=Array.from(f.querySelectorAll('details[open]')).map(function(x){return x.dataset.group});f.innerHTML=d.feed;f.querySelectorAll('details').forEach(function(x){if(open.indexOf(x.dataset.group)>=0)x.open=true})}if(d.key!==live.dataset.key){source.close();location.reload()}};
})();
</script>`

// The markup mirrors web/app/board.tsx; icons come from the same package
// through the sprite the web build writes.
var shellPage = template.Must(template.New("shell").Parse(`{{define "icon"}}<svg viewBox="0 0 24 24" aria-hidden="true"><use href="/nav-icons.svg#{{.}}"></use></svg>{{end}}<!doctype html><html lang="en" data-zeo-app="harnessdoctor"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{{.Title}} · Harnessdoctor</title><link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 40 40'%3E%3Crect width='40' height='40' rx='11' fill='%23253c38'/%3E%3Cpath d='M6 21h7l4-10 5 18 4-10h8' fill='none' stroke='%23ffc36b' stroke-width='3.3' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E"><link rel="stylesheet" href="/shell.css"></head><body><script>var hdTheme=(function(){var m=matchMedia('(prefers-color-scheme: dark)');function apply(){var t='';try{t=localStorage.getItem('hd-theme')}catch(e){}document.documentElement.dataset.zeoTheme=t==='Dark'||t==='System'&&m.matches?'dark':'light'}apply();m.addEventListener('change',apply);return apply})()</script>{{if .Signed}}<div class="shell"><header class="mobilehead"><button id="menu" aria-label="Open navigation">{{template "icon" "menu"}}</button><a class="brand" href="/"><img src="/mark.svg" alt="">Harnessdoctor</a></header><button id="scrim" class="scrim" aria-label="Close navigation" hidden></button><aside id="aside"><a class="brand" href="/"><img src="/mark.svg" alt="">Harnessdoctor</a><small class="sectionlabel">WORKSPACE</small><nav><a class="navlink" href="/sessions">{{template "icon" "layers"}}<span>Sessions</span></a><a class="navlink" href="/repositories">{{template "icon" "repositories"}}<span>Repositories</span></a><a class="navlink {{if eq .Chosen "devices"}}chosen{{end}}" href="/devices">{{template "icon" "devices"}}<span>Devices</span>{{if .Dot}}<i class="dot {{.Dot}}" title="Device status: {{.Dot}}"></i>{{end}}</a><a class="navlink {{if eq .Chosen "settings"}}chosen{{end}}" href="/settings">{{template "icon" "settings"}}<span>Settings</span></a>{{if .ShowStart}}<a class="navlink" href="/start">{{template "icon" "terminal"}}<span>Get started</span></a>{{end}}</nav><div class="sidefoot">{{template "icon" "devices"}}<div><strong>Collector workspace</strong><small>Monitor v{{.Version}}</small></div><a class="help" href="/start">Help</a></div></aside><main><header class="top"><span>{{template "icon" "house"}} Workspace {{template "icon" "chevron"}} <strong>{{.Title}}</strong></span></header><div class="content">{{.Body}}</div></main></div>{{else}}<main class="public"><div class="brand"><svg viewBox="0 0 40 40" aria-hidden="true"><rect width="40" height="40" rx="11" fill="#253c38"/><path d="M6 21h7l4-10 5 18 4-10h8" fill="none" stroke="#ffc36b" stroke-width="3.3" stroke-linecap="round" stroke-linejoin="round"/></svg>Harnessdoctor</div>{{.Body}}</main>{{end}}` + liveScript + `</body></html>`))

// render writes one page inside the shell. body is a template over data.
func render(w http.ResponseWriter, status int, view shellView, body *template.Template, data any) {
	var out bytes.Buffer
	if err := body.Execute(&out, data); err != nil {
		http.Error(w, "unable to render page", 500)
		return
	}
	view.Body = template.HTML(out.String())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	shellPage.Execute(w, view)
}
