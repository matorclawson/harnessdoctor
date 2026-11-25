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

//go:embed web/brand/theme.css
var themeCSS string

const extraCSS = `
.public{max-width:46rem;margin:0 auto;padding:24px 16px}
.steps{display:flex;flex-wrap:wrap;gap:8px;list-style:none;padding:0;counter-reset:step}
.steps li{counter-increment:step;border:1px solid var(--line);border-radius:7px;padding:6px 10px;color:var(--muted);font-size:13px}
.steps li:before{content:counter(step) ". "}
.steps li.done{background:var(--workbg);color:var(--workfg)}
.steps li.done:after{content:" ✓"}
.steps li.current{border-color:var(--teal);color:var(--ink);font-weight:650}
.steps li.failed{background:var(--attbg);color:var(--attfg)}
.bigcode{display:block;font:600 34px var(--font-mono);letter-spacing:.08em;margin:12px 0;overflow-wrap:anywhere}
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
.alert{background:var(--attbg);color:var(--attfg);border-radius:7px;padding:10px 12px}
@media(max-width:800px){.shell.server>aside{display:block;position:static;height:auto;padding:6px 10px;border-right:0;border-bottom:1px solid var(--line)}.shell.server .brand,.shell.server .sectionlabel{display:none}.shell.server nav{display:flex;gap:4px;overflow-x:auto}.shell.server .navlink{width:auto;flex:0 0 auto;padding:8px 10px}.shell.server .dot{margin-left:6px}}
`

// shellCSS is the app stylesheet without its build-time directives.
func shellCSS() string {
	var out strings.Builder
	for _, sheet := range []string{themeCSS, appCSS} {
		for _, line := range strings.Split(sheet, "\n") {
			if strings.HasPrefix(line, "@import") {
				continue
			}
			out.WriteString(strings.Replace(line, "@theme static {", ":root{", 1))
			out.WriteString("\n")
		}
	}
	return out.String() + extraCSS
}

type shellView struct {
	Title  string
	Chosen string
	Dot    string
	Signed bool
	Body   template.HTML
}

const liveScript = `<script>
(function(){
var live=document.getElementById('live');
function tick(){var t=document.getElementById('timer');if(!t)return;var n=Math.floor(Date.now()/1000);var left=Number(t.dataset.expires)-n;t.textContent='Elapsed '+Math.max(0,n-Number(t.dataset.started))+' s'+(left>0?' · expires in '+Math.floor(left/60)+':'+String(left%60).padStart(2,'0'):' · expired')}
tick();setInterval(tick,1000);
document.querySelectorAll('[data-copy]').forEach(function(b){b.onclick=function(){navigator.clipboard.writeText(b.dataset.copy).then(function(){b.textContent='Copied'})}});
var auto=document.getElementById('auto');if(auto){auto.submit();return}
if(!live)return;
var source=new EventSource(live.dataset.stream);
source.onmessage=function(e){var d=JSON.parse(e.data);var f=document.getElementById('feed');if(f&&d.feed)f.innerHTML=d.feed;if(d.key!==live.dataset.key){source.close();location.reload()}};
})();
</script>`

var shellPage = template.Must(template.New("shell").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{{.Title}} · Harnessdoctor</title><link rel="stylesheet" href="/shell.css"></head><body>{{if .Signed}}<div class="shell server"><header class="mobilehead">Harnessdoctor</header><aside><div class="brand">Harnessdoctor</div><small class="sectionlabel">WORKSPACE</small><nav aria-label="Workspace"><a class="navlink" href="/sessions"><span>Session overview</span></a><a class="navlink" href="/attention"><span>Attention queue</span></a><a class="navlink" href="/repositories"><span>Repositories</span></a><a class="navlink {{if eq .Chosen "devices"}}chosen{{end}}" href="/devices"><span>Devices</span>{{if .Dot}}<i class="dot {{.Dot}}" title="Device status: {{.Dot}}"></i>{{end}}</a><a class="navlink {{if eq .Chosen "activity"}}chosen{{end}}" href="/activity"><span>Activity</span></a><a class="navlink" href="/settings"><span>Settings</span></a><a class="navlink" href="/start"><span>Get started</span></a></nav></aside><main><header class="top"><span>Workspace › {{.Title}}</span></header><div class="content">{{.Body}}</div></main></div>{{else}}<main class="public"><div class="brand">Harnessdoctor</div>{{.Body}}</main>{{end}}` + liveScript + `</body></html>`))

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
