package main

import (
	"html/template"
	"strings"
)

// A command is shown as one block: who runs it and where, the command with the
// parts that differ per case marked, and one Copy button.
type commandView struct {
	Label, Text string
	Shown       template.HTML
}

func commandBlock(label, text string, varying ...string) commandView {
	shown := template.HTMLEscapeString(text)
	for _, v := range varying {
		if v != "" {
			v = template.HTMLEscapeString(v)
			shown = strings.ReplaceAll(shown, v, "<mark>"+v+"</mark>")
		}
	}
	return commandView{label, text, template.HTML(shown)}
}

const commandTemplate = `{{define "cmd"}}<div class="cmdblock"><p class="runas">{{.Label}}</p><div class="command"><code>{{.Shown}}</code><button type="button" class="action quiet" data-copy="{{.Text}}">Copy</button></div></div>{{end}}`

// releaseFile is the collector file for the computer the browser runs on.
func releaseFile(agent string) string {
	platform := "darwin-arm64"
	switch {
	case strings.Contains(agent, "Linux") && (strings.Contains(agent, "aarch64") || strings.Contains(agent, "arm64")):
		platform = "linux-arm64"
	case strings.Contains(agent, "Linux"):
		platform = "linux-amd64"
	}
	return "harnessdoctor-" + version + "-collector-" + platform
}

// ownerReplace updates a sign-in CLI that is already installed.
func ownerReplace(agent string) commandView {
	file := releaseFile(agent)
	return commandBlock(runOwner, "chmod +x "+file+" && ./"+file+" install --collector "+replaceFlag, file)
}

func ownerInstall(agent string) commandView {
	file := releaseFile(agent)
	return commandBlock(runOwner, "chmod +x "+file+" && ./"+file+" install --collector", file)
}
