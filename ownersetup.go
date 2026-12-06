package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

// The owner sets a username and password in a browser. What proves that they
// may is a link that only someone able to run a command as the server's account
// can make: harnessdoctor-upgrade setup, which needs sudo. The link carries a
// random code after the #, where it is not sent in a request line. The server
// reads only the code's hash. A link works once and for a short time.

const (
	setupAddressFile = "setup-address.json"
	setupCodeFile    = "setup-code.json"
	setupCodeLength  = 16 // 80 bits
	setupMinutes     = 15
)

// setupAddress is the address people open, recorded by the running server.
type setupAddress struct{ Public string }

type setupCode struct {
	Hash    []byte
	Expires int64
}

func publicAddress(listen, names string, direct bool) string {
	for _, name := range strings.Split(names, ",") {
		if name = strings.ToLower(strings.TrimSpace(name)); name != "" {
			return "https://" + name
		}
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		host, port = listen, "8812"
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	if direct {
		return "https://" + net.JoinHostPort(host, port)
	}
	return "http://" + net.JoinHostPort(host, port)
}

var currentUID = os.Getuid

// isTerminal reports whether a person can be reading f.
var isTerminal = func(f any) bool {
	file, ok := f.(*os.File)
	if !ok {
		return false
	}
	var state syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), uintptr(readTermios), uintptr(unsafe.Pointer(&state)))
	return errno == 0
}

const setupUsage = "usage: harnessdoctor setup DATA, with the server's -data directory; run it as the server's account"

// setupCommand is run on the server host, usually through
// harnessdoctor-upgrade setup. It prints one link.
func setupCommand(args []string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New(setupUsage)
	}
	uid := currentUID()
	if uid == 0 {
		return errors.New("setup never runs as root. Run it as the account that runs the server, which should own the data directory")
	}
	// A link in a log or a saved output would hand the server to its reader.
	if !isTerminal(out) {
		return fmt.Errorf("the link is shown only in a terminal, so that it is not saved to a file or a log. Run this command yourself in a terminal, without redirecting its output (running as uid %d)", uid)
	}
	dir := filepath.Join(args[0], "live")
	// Files written by another account could not be read or spent by the server.
	if info, err := os.Stat(dir); err == nil {
		if owner, ok := info.Sys().(*syscall.Stat_t); ok && int(owner.Uid) != uid {
			return fmt.Errorf("run this as the account that owns %s", dir)
		}
	}
	path := filepath.Join(dir, setupAddressFile)
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return fmt.Errorf("there is no %s. Check that the server is running 0.5.1 or later with this data directory, then run this again", path)
	}
	if err != nil {
		return fmt.Errorf("cannot read %s. Run this as the server's account (%w)", path, err)
	}
	var address setupAddress
	if json.Unmarshal(b, &address) != nil || address.Public == "" {
		return fmt.Errorf("%s is damaged. Restart the server, then run this again", path)
	}
	code := newCode(setupCodeLength)
	hash := sha256.Sum256([]byte(code))
	// A newer link replaces an unused one, and never while one is being used.
	unlock, err := lockSetup(dir)
	if err != nil {
		return fmt.Errorf("could not lock the link's record. Run this as the server's account (%w)", err)
	}
	err = atomicJSON(filepath.Join(dir, setupCodeFile), setupCode{Hash: hash[:], Expires: now() + setupMinutes*60})
	// Released before anything is printed: a stalled terminal must not hold it.
	unlock()
	if err != nil {
		return fmt.Errorf("could not write the link's record. Run this as the server's account (%w)", err)
	}
	if _, err = os.Stat(filepath.Join(dir, passwordFile)); err == nil {
		fmt.Fprintln(out, "A password is already set. Using this link replaces it and signs everyone out.")
	}
	fmt.Fprintf(out, "Open this link in your browser. It works once, for %d minutes:\n  %s/setup#%s\n", setupMinutes, address.Public, showCode(code))
	return nil
}

// upgradeHelper is where the upgrade script installs itself.
var upgradeHelper = "/usr/local/bin/harnessdoctor-upgrade"

const (
	runAdministrator = "Run as: an administrator · On: the server · Needs sudo"
	runServerAccount = "Run as: the account that runs the server · On: the server · No sudo"
)

// setupHint is the command that works as written on this install, and who runs
// it. release is where the server runs from, executable the running program and
// data the server's -data directory. command is empty when there is none to
// give, and runAs then says so.
func setupHint(release, executable, data string) (command, runAs string) {
	// The upgrader makes BASE/current readable by root alone, and macOS then
	// refuses the server's account to read where it points, although it may
	// follow it. So the working directory is asked of the kernel, which answers
	// without links, and not taken from PWD.
	if release == "." {
		if dir, err := syscall.Getwd(); err == nil {
			release = dir
		}
	}
	if abs, err := filepath.Abs(release); err == nil {
		release = abs
	}
	physical, err := filepath.EvalSymlinks(release)
	if err != nil {
		physical = release
	}
	if command := managedCommand(physical, executable); command != "" {
		return command, runAdministrator
	}
	// Any other install: the running program itself, with its data.
	abs, err := filepath.Abs(data)
	if err != nil || !runnable(executable) {
		return "", noSetupCommand
	}
	return shellWord(executable) + " setup " + shellWord(abs), runServerAccount
}

// managedCommand is the sudo command of a managed install, or nothing. The page
// tells an administrator to run it as root, so it is given only when, as
// upgrade.sh requires, no other account could have written what would run.
func managedCommand(release, executable string) string {
	// A managed install runs from BASE/releases/VERSION, selected by
	// BASE/current. An installed CLI also has a releases directory, but no
	// current link.
	releases := filepath.Dir(release)
	if filepath.Base(releases) != "releases" {
		return ""
	}
	// Compared by following, never by reading a link: see setupHint.
	current := filepath.Join(filepath.Dir(releases), "current")
	if !sameDir(current, release) {
		return ""
	}
	if dir := filepath.Dir(executable); !sameDir(dir, release) && !sameDir(dir, filepath.Join(release, "bin")) {
		return ""
	}
	if !trustedDirs(release) || ownedBy(current) == nil {
		return ""
	}
	script := ownedBy(filepath.Join(release, "upgrade.sh"))
	if script == nil || !script.Mode().IsRegular() || script.Mode().Perm()&0400 == 0 {
		return ""
	}
	// What is printed is what was checked: a link on the way to a printed path
	// could lead elsewhere. So the helper is named only if no part of its path
	// is a link, and the script by the release directory itself.
	dir := filepath.Dir(upgradeHelper)
	if resolved, err := filepath.EvalSymlinks(dir); err == nil && resolved == dir && trustedDirs(dir) {
		helper := ownedBy(upgradeHelper)
		if helper != nil && helper.Mode().IsRegular() && helper.Mode().Perm()&0100 != 0 {
			if b, err := os.ReadFile(upgradeHelper); err == nil && bytes.Contains(b, []byte("harnessdoctor-upgrade setup")) {
				return "sudo " + upgradeHelper + " setup"
			}
		}
	}
	return "sudo sh " + shellWord(filepath.Join(release, "upgrade.sh")) + " setup"
}

// sameDir reports whether two paths lead to one directory.
func sameDir(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil || !x.IsDir() {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// trustedUID owns a managed install, and trustedTop is where the walk up its
// directories ends. Tests, which cannot own files as root, change both.
var (
	trustedUID = 0
	trustedTop = "/"
)

// ownedBy describes path, without following a link, if the trusted account owns
// it and, unless it is a link, nobody else can write it.
func ownedBy(path string) os.FileInfo {
	info, err := os.Lstat(path)
	if err != nil {
		return nil
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != trustedUID || info.Mode()&os.ModeSymlink == 0 && info.Mode().Perm()&0022 != 0 {
		return nil
	}
	return info
}

// trustedDirs reports whether dir and every directory above it are trusted.
func trustedDirs(dir string) bool {
	for {
		info := ownedBy(dir)
		if info == nil || !info.IsDir() {
			return false
		}
		if dir == trustedTop || dir == filepath.Dir(dir) {
			return true
		}
		dir = filepath.Dir(dir)
	}
}

// runnable reports whether path is a program that can be run.
func runnable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}

const noSetupCommand = "This install cannot offer a first sign-in from this page: the server cannot tell which command would work. See DEPLOYMENT.md, First claim."

var serverExecutable = os.Executable

// shellWord quotes s for a POSIX shell when it needs it.
func shellWord(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// setupHint is the command for this server. The state lives in DATA/live.
func (a *access) setupHint() (command, runAs string) {
	data := "data"
	if a.fleet != nil {
		data = filepath.Dir(filepath.Dir(a.fleet.path))
	}
	executable, err := serverExecutable()
	if err != nil {
		executable = ""
	}
	return setupHint(releaseDir, executable, data)
}

// setupAdvice is one sentence that points at the command.
func (a *access) setupAdvice() string {
	command, none := a.setupHint()
	if command == "" {
		return none
	}
	return "To sign in, run on the server: " + command
}

type runBlock struct{ Command, RunAs string }

func (a *access) runBlock() runBlock {
	command, runAs := a.setupHint()
	return runBlock{command, runAs}
}

// ownerCommand is the one command, ready to copy.
const ownerCommand = `{{define "setupcommand"}}{{if .Command}}<div class="cmdblock"><p class="runas">{{.RunAs}}</p><div class="command"><code>{{.Command}}</code><button type="button" class="action quiet" data-copy="{{.Command}}">Copy</button></div></div>{{else}}<p class="alert">{{.RunAs}}</p>{{end}}{{end}}`

type setupView struct {
	CSRF, Message, User string
	// Code is empty on a first visit: the page's script reads it from the link.
	Code string
	// Dead says the link cannot be used, so only the command helps.
	Dead, Replaces bool
	Setup          runBlock
}

var setupPage = template.Must(template.New("setup").Parse(ownerCommand + `<div class="signin"><h1>Set your username and password</h1>{{if .Message}}<p class="alert" role="alert">{{.Message}}</p>{{end}}{{if .Dead}}{{template "setupcommand" .Setup}}<p class="reason">Run it yourself in a terminal, then open the link it prints.</p>{{else}}{{if .Replaces}}<p>A password is already set. Saving replaces it and signs everyone out.</p>{{end}}<section class="panel setting"><form method="post" action="/setup"><input type="hidden" name="csrf" value="{{.CSRF}}"><label>Setup code, filled in from your link<input class="field" required name="code" id="setup-code" value="{{.Code}}" autocomplete="off" autocapitalize="characters" spellcheck="false"></label><label>Username<input class="field" required name="username" value="{{.User}}" maxlength="64" autocomplete="username" autocapitalize="none" spellcheck="false"></label><label>Password, at least 12 characters<input class="field" required type="password" name="password" minlength="12" autocomplete="new-password"></label><label>Password again<input class="field" required type="password" name="repeat" minlength="12" autocomplete="new-password"></label><button class="action">Save and sign in</button></form></section><p class="reason">No link? On the server, an administrator runs:</p>{{template "setupcommand" .Setup}}{{end}}</div>`))

func (a *access) showSetup(w http.ResponseWriter, r *http.Request, status int, v setupView) {
	v.CSRF = a.mac(a.cookie(w, r, "login"))
	v.Setup = a.runBlock()
	if a.fleet != nil {
		stored, _ := usablePassword(a.fleet)
		v.Replaces = stored != nil
	}
	render(w, status, shellView{Title: "Set password"}, setupPage, v)
}

// newPasswordProblem says what is wrong with a chosen name and password.
func newPasswordProblem(user, password, repeat string) string {
	switch {
	case user == "" || user != label(user):
		return "Choose a username of up to 64 printable characters."
	case utf8.RuneCountInString(password) < passwordShortest:
		return "The new password needs at least 12 characters."
	case len(password) > passwordLongest:
		return "The new password is too long."
	case password != repeat:
		return "The two new passwords differ."
	case strings.EqualFold(password, user):
		return "The password must differ from the username."
	}
	return ""
}

// dropSetupLink ends an unused link.
func (a *access) dropSetupLink(f *fleet) error {
	if f == nil {
		return nil
	}
	unlock, err := lockSetup(filepath.Dir(f.path))
	if err != nil {
		return err
	}
	defer unlock()
	a.passwords.Lock()
	defer a.passwords.Unlock()
	return removeSynced(filepath.Join(filepath.Dir(f.path), setupCodeFile))
}

// lockSetup holds the link's record against other processes and requests.
func lockSetup(dir string) (unlock func(), err error) {
	file, err := os.OpenFile(filepath.Join(dir, "setup.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return func() { file.Close() }, nil
}

const deadLink = "That link no longer works. Make a new one on the server:"

// finishSetup takes a link's code with the chosen name and password. The code
// is spent before anything it grants is written.
func (a *access) finishSetup(w http.ResponseWriter, r *http.Request, f *fleet) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	t := a.session(r, "login")
	user, password := strings.TrimSpace(r.FormValue("username")), r.FormValue("password")
	entered := r.FormValue("code")
	again := setupView{User: label(user), Code: label(entered)}
	refuse := func(status int, message string) {
		again.Message = message
		a.showSetup(w, r, status, again)
	}
	if t == "" || !hmac.Equal([]byte(a.mac(t)), []byte(r.FormValue("csrf"))) {
		refuse(403, "That form expired. Try again.")
		return
	}
	// The setup command is another process: the record stays locked from its
	// check until it is spent. It is taken before a.passwords, so that waiting
	// for it never delays password sign-in.
	unlock, err := lockSetup(filepath.Dir(f.path))
	if err != nil {
		refuse(503, "The password could not be saved. Check the server's disk, then try again.")
		return
	}
	defer unlock()
	a.passwords.Lock()
	defer a.passwords.Unlock()
	codePath := filepath.Join(filepath.Dir(f.path), setupCodeFile)
	var issued setupCode
	b, err := os.ReadFile(codePath)
	if err == nil {
		err = json.Unmarshal(b, &issued)
	}
	hash := sha256.Sum256([]byte(extractCode(entered, setupCodeLength)))
	live := err == nil && issued.Expires > time.Now().Unix()
	if !live || !hmac.Equal(hash[:], issued.Hash) {
		// Only wrong codes against a live link are counted, apart from
		// password attempts: the right code and the password always get in.
		if live {
			if wait := attemptWait(&a.setupAttempts, clientAddress(r)); wait > 0 {
				w.Header().Set("Retry-After", strconv.FormatInt(wait, 10))
				refuse(429, waitText(wait))
				return
			}
		}
		again = setupView{Dead: true}
		refuse(403, deadLink)
		return
	}
	// A typing mistake in what follows leaves the link usable.
	if problem := newPasswordProblem(user, password, r.FormValue("repeat")); problem != "" {
		refuse(400, problem)
		return
	}
	made, err := newPassword(user, password, a.iterations)
	if err == nil {
		err = removeSynced(codePath)
	}
	if err != nil {
		refuse(503, "The password could not be saved. Check the server's disk, then try again.")
		return
	}
	// Whoever could make the link has the server's own authority.
	made.SetBy = recoveryOrigin
	a.mu.Lock()
	f.Lock()
	claiming := !f.claimed()
	if f.stuck() {
		err = errors.New("collector store needs recovery")
	} else {
		if claiming {
			f.state.Claimed = now()
		}
		made.Epoch = f.state.PasswordEpoch
		if err = atomicJSON(f.path, f.state); err != nil {
			f.failed = true
		}
	}
	f.Unlock()
	if err == nil {
		err = atomicJSON(passwordPath(f), made)
	}
	if err == nil {
		// Everyone signs in again, with the new password.
		clear(a.flows)
		clear(a.sessions)
		clear(a.pending)
		clear(a.origin)
		clear(a.slots)
	}
	a.mu.Unlock()
	if err != nil {
		log.Print("could not save the sign-in password")
		again = setupView{Dead: true}
		refuse(503, "The password could not be saved. Check the server's disk, then make a new link:")
		return
	}
	if claiming {
		log.Print("ownership claimed")
		a.feed.add("Ownership of this server was claimed.")
	}
	a.feed.add("The sign-in password was set from a setup link.")
	key := digest([]byte(a.cookie(w, r, "owner")))
	a.mu.Lock()
	a.origin[key] = passwordOrigin
	a.mu.Unlock()
	http.Redirect(w, r, landing(f), 303)
}
