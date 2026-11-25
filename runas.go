package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// Every command we show carries a label directly above it: which account, which
// machine and whether sudo.

func runAs(who, where string, sudo bool) string {
	answer := "No sudo"
	if sudo {
		answer = "Needs sudo"
	}
	return "Run as: " + who + " · On: " + where + " · " + answer
}

var (
	runSessions = runAs("your sessions' account (e.g. rodbot)", "the machine that runs the sessions", false)
	runOwner    = runAs("your own account, outside tmux", "your own computer", false)
	runPane     = runAs("your sessions' account, in the session's tmux pane", "the machine that runs the sessions", false)
)

// sessionsLabel names the account and machine when they are known.
func sessionsLabel(host, name string) string {
	if name == "" || host == "" {
		return runSessions
	}
	return runAs(name+" (your sessions' account)", host, false)
}

// shown puts the label directly above a command printed by the CLI.
func shown(label, command string) string { return label + "\n  " + command }

// rootRefusal stops the commands that act for one person's account from running
// as root, and names the right context.
func rootRefusal(uid int, args []string) error {
	if uid != 0 || len(args) == 0 {
		return nil
	}
	label := runSessions
	switch args[0] {
	case "login":
		label = runOwner
	case "register":
		label = runPane
	case "collector", "upgrade":
	case "install":
		if !contains(args[1:], "--collector") {
			return nil
		}
		if contains(args[1:], replaceFlag) {
			label = runOwner
		}
	default:
		return nil
	}
	host, _ := reporter()
	command := "harnessdoctor " + strings.Join(args, " ")
	if args[0] == "install" {
		command = "./FILE " + strings.Join(args, " ")
	}
	return fmt.Errorf("refusing to run as root on %s: this command acts for one account, and root's files and tmux server are not yours.\nLeave sudo or the root shell, then:\n%s", host, shown(label, command))
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// collectorAccountRefusal keeps a collector out of the account that signs in.
func collectorAccountRefusal(dir, command string) error {
	if !fileExists(dir + string(os.PathSeparator) + "owner.json") {
		return nil
	}
	host, name := reporter()
	return errors.New("refusing to pair a collector: " + name + " on " + host + " holds your sign-in CLI, and a collector belongs in the account that runs your sessions. If you alone run programs here, add --same-account. Otherwise switch accounts, then:\n" + shown(runSessions, command))
}
