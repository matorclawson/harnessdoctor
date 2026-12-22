package main

import (
	"html/template"
	"net/http"
	"sort"
	"time"
)

// Devices is one short list and one button. Adding a device is its own screen.

type deviceRow struct {
	ID, Name, Kind, Status, Tone, Seen, Version string
	Revocable                                   bool
	Note, Usage, Lost                           string
	Update                                      *commandView
}

type devicesView struct {
	CSRF             string
	HasPassword      bool
	Active, Inactive []deviceRow
	Hidden           string
	// Install and Register are the two commands of the Add device / Setup dialog.
	Install, Register commandView
}

func when(at int64) string { return time.Unix(at, 0).UTC().Format("2 Jan 15:04 UTC") }

// describe turns a device record into words. The caller holds the fleet lock.
func describe(d *device, server, agent string) (deviceRow, bool) {
	row := deviceRow{ID: d.ID, Name: named(d.Host, d.User), Kind: "Collector", Seen: "Never", Version: d.Version, Revocable: d.Status != "revoked"}
	if d.Owner {
		row.Kind, row.Seen = "Your sign-in CLI", "—"
	} else if d.Last > 0 {
		row.Seen = when(d.Last)
	}
	// A device that reported a name keeps it; one that never did says so,
	// whether or not it is still active.
	unnamed := d.Host == ""
	if unnamed {
		row.Name = "Unnamed device"
	}
	active := true
	switch d.Health() {
	case "revoked":
		row.Status, row.Tone, active = "Revoked", "off", false
	case "expired":
		row.Status, row.Tone, active, row.Revocable = "Expired", "off", false, false
	case "pending":
		row.Status, row.Tone = "Waiting", "wait"
	case "stale":
		row.Status, row.Tone = "Offline since "+when(d.Last), "bad"
	case "live":
		row.Status, row.Tone = "Connected", "good"
	default:
		row.Status, row.Tone = "Waiting", "wait"
		if d.Owner {
			row.Status, row.Tone = "Ready", "good"
		}
	}
	if !active {
		return row, false
	}
	if unnamed {
		row.Name = "Unnamed device (update its CLI to show a name)"
	}
	if !d.Owner && d.Status == "approved" {
		row.Usage = usageSentence(d.Usage)
	}
	if d.Dropped > 0 {
		row.Lost = plural(int(d.Dropped), "observation") + " lost before the server received them"
	}
	switch {
	case d.Owner && unnamed:
		c := ownerReplace(agent)
		row.Update = &c
		row.Note = "Take the file from a release, check its SHA256 yourself, then run this. Never take it from this server."
	case !d.Owner && (unnamed || d.Status == "approved" && outdated(d.Version)):
		c := commandBlock(runSessions, installCommand(server), server)
		row.Update = &c
		row.Note = "Update the CLI on that machine."
	}
	return row, true
}

func (a *access) devices(w http.ResponseWriter, r *http.Request, f *fleet, csrf string) {
	server, agent := scheme(r)+"://"+r.Host, r.UserAgent()
	stored, _ := usablePassword(f)
	v := devicesView{CSRF: csrf, HasPassword: stored != nil}
	v.Install = commandBlock(runSessions, installCommand(server), server)
	v.Register = commandBlock(runPane, "harnessdoctor register --harness none", "none")
	f.Lock()
	for _, d := range f.state.Devices {
		if row, active := describe(d, server, agent); active {
			v.Active = append(v.Active, row)
		} else {
			v.Inactive = append(v.Inactive, row)
		}
	}
	for _, k := range f.state.Readers {
		if k.Status == "approved" {
			v.Active = append(v.Active, k.row())
		}
	}
	f.Unlock()
	for _, rows := range [][]deviceRow{v.Active, v.Inactive} {
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].Kind != rows[j].Kind {
				return rows[i].Kind < rows[j].Kind
			}
			if rows[i].Name != rows[j].Name {
				return rows[i].Name < rows[j].Name
			}
			return rows[i].ID < rows[j].ID
		})
	}
	v.Hidden = plural(len(v.Inactive), "inactive device")
	render(w, 200, a.shellFor(f, "Devices", "devices"), devicesPage, v)
}

var devicesPage = template.Must(template.New("devices").Funcs(template.FuncMap{
	"rows": func(list []deviceRow, csrf string) any {
		return struct {
			Rows []deviceRow
			CSRF string
		}{list, csrf}
	},
}).Parse(commandTemplate + `{{define "rows"}}<table class="devices"><thead><tr><th>Name</th><th>Kind</th><th>Status</th><th>Version</th><th>Last seen</th><th><span class="sr">Actions</span></th></tr></thead><tbody>{{range .Rows}}<tr><td data-label="Name"><strong>{{.Name}}</strong></td><td data-label="Kind">{{.Kind}}</td><td data-label="Status"><span class="state {{.Tone}}">{{.Status}}</span></td><td data-label="Version">{{if .Version}}{{.Version}}{{else}}—{{end}}</td><td data-label="Last seen">{{.Seen}}</td><td class="actions"><details class="menu"><summary aria-label="Actions for {{.Name}}">⋯</summary><div><p>Details</p><p>ID <code>{{.ID}}</code></p>{{if .Version}}<p>CLI version {{.Version}}</p>{{end}}{{if .Usage}}<p>{{.Usage}}</p>{{end}}{{if .Lost}}<p>{{.Lost}}</p>{{end}}{{if .Revocable}}<form method="post" action="/collectors/revoke"><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="id" value="{{.ID}}"><button class="action quiet">Revoke</button></form><p>Revoking also signs out the browsers it signed in.</p>{{end}}</div></details></td></tr>{{if .Update}}<tr class="note"><td colspan="6"><p>{{.Note}}</p>{{template "cmd" .Update}}</td></tr>{{end}}{{end}}</tbody></table>{{end}}<h1>Devices</h1>
<p><a class="action primary" href="/devices/add" data-dialog="setup">Add device / Setup</a></p>
<dialog id="setup" class="setupdlg"><h2>Add device / Setup</h2><h3>Connect a host</h3><p>On the machine that runs your sessions, install the CLI and pair it. You approve it here.</p>{{template "cmd" .Install}}<h3>Register a session</h3><p>In the tmux pane that runs a session, replace <code>none</code> with the name of the harness (for example <code>claude-code</code> or <code>codex</code>). Registrations are picked up automatically.</p>{{template "cmd" .Register}}<p><a href="/devices/add">Pair a collector or your own sign-in CLI step by step</a></p><p><button type="button" class="action quiet" data-close="setup">Close</button></p></dialog>
<section class="panel setting">{{if .Active}}{{template "rows" (rows .Active .CSRF)}}{{else}}<p>No devices yet.</p>{{end}}{{if .Inactive}}<details class="inactive"><summary>Show {{.Hidden}}</summary>{{template "rows" (rows .Inactive .CSRF)}}</details>{{end}}</section>
<div class="quietbar"><form method="post" action="/owner/logout"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="action quiet">Sign out this browser</button></form><form method="post" action="/owner/revoke"><input type="hidden" name="csrf" value="{{.CSRF}}"><button class="action quiet">Sign out everywhere{{if .HasPassword}} and turn off the password{{end}}</button></form><a href="/activity">See all activity</a></div>{{if .HasPassword}}<p class="reason">Sign out everywhere also removes the password. You will need to run a command on the server to set a new one; <a href="/account">Account</a> shows it.</p>{{end}}`))

var choosePage = template.Must(template.New("choose").Parse(`<h1>Add a device</h1>
<p class="reason">Step 1: choose what you are adding.</p>
<form method="post" action="/devices/add"><input type="hidden" name="csrf" value="{{.}}">
<section class="panel setting"><p>A machine that runs your sessions. It reports what they are doing and cannot sign anyone in.</p><button class="action" name="kind" value="collector">Collector on a machine that runs sessions</button></section>
<section class="panel setting"><p>A computer of your own, to sign in browsers. Never an account that runs sessions.</p><button class="action quiet" name="kind" value="owner">My own CLI for signing in</button></section>
</form>
<section class="panel setting"><h2>Read-only key</h2>
<p>On the account that will read the board, run <code>harnessdoctor reader pair https://YOUR-SERVER</code>, replacing the example URL with your server's address.</p>
<p>Open the link printed by the terminal in a browser signed in as owner. Enter the terminal code, allow the read-only key, then paste the browser code back into the terminal.</p>
<p>Run <code>harnessdoctor status --json</code> from the paired account to read sessions and pull request counts. The key cannot change anything or sign anyone in, and it belongs to one account on one machine.</p></section>
<p><a href="/devices">Back to Devices</a></p>`))
