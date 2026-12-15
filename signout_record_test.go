package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// This reproduces the current helper's unsafe ordering using disposable state.
// It is not a regression test for a fence: the unsafe behavior is expected.
func TestUpgradeHelperRestoresPreSignOutPassword(t *testing.T) {
	testUpgradeHelperRestoresPreSignOutPassword(t, "interrupt", false)
}

func TestUpgradeHelperHealthTimeoutRestoresPreSignOutPassword(t *testing.T) {
	if os.Getenv("HD_RUN_SLOW_UPGRADE_TEST") != "1" {
		t.Skip("set HD_RUN_SLOW_UPGRADE_TEST=1 to exercise the full health timeout")
	}
	testUpgradeHelperRestoresPreSignOutPassword(t, "health-timeout", false)
}

func TestUpgradeHelperRealServerRestoresPreSignOutPassword(t *testing.T) {
	if os.Getenv("HD_RUN_REAL_SERVER_UPGRADE_TEST") != "1" {
		t.Skip("set HD_RUN_REAL_SERVER_UPGRADE_TEST=1 to build and run the server fixture")
	}
	testUpgradeHelperRestoresPreSignOutPassword(t, "interrupt", true)
}

func TestUpgradeHelperRealServerHealthTimeoutRestoresPreSignOutPassword(t *testing.T) {
	if os.Getenv("HD_RUN_REAL_SERVER_UPGRADE_TEST") != "1" || os.Getenv("HD_RUN_SLOW_UPGRADE_TEST") != "1" {
		t.Skip("set HD_RUN_REAL_SERVER_UPGRADE_TEST=1 and HD_RUN_SLOW_UPGRADE_TEST=1")
	}
	testUpgradeHelperRestoresPreSignOutPassword(t, "health-timeout", true)
}

func TestUpgradeHelperRealServerHealthReadFailure(t *testing.T) {
	if os.Getenv("HD_RUN_REAL_SERVER_UPGRADE_TEST") != "1" || os.Getenv("HD_RUN_SLOW_UPGRADE_TEST") != "1" {
		t.Skip("set HD_RUN_REAL_SERVER_UPGRADE_TEST=1 and HD_RUN_SLOW_UPGRADE_TEST=1")
	}
	testUpgradeHelperRestoresPreSignOutPassword(t, "health-timeout", true)
}

// This subprocess serves the real handlers against the helper's disposable
// data. It is a test process, not the packaged server or the service manager.
func TestUpgradeSignOutHTTPProcess(t *testing.T) {
	dir := os.Getenv("HD_REPRO_SERVER_DATA")
	if dir == "" {
		t.Skip("subprocess fixture")
	}
	control := os.Getenv("HD_REPRO_SERVER_CONTROL")
	e, err := open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer e.node.Close()
	f, err := openFleet(dir, e)
	if err != nil {
		t.Fatal(err)
	}
	e.fleet, e.split = f, true
	a, err := newAccess("127.0.0.1:8812", "", os.Getenv("HD_REPRO_SERVER_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	a.iterations = 1000
	server := httptest.NewUnstartedServer(a.wrap(handler(e, false, t.TempDir()), f))
	a.allowed[server.Listener.Addr().String()] = true
	server.Start()
	defer server.Close()
	if err := os.WriteFile(filepath.Join(control, "server-url"), []byte(server.URL), 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(25 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(control, "server-stop")); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("server fixture timed out")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func testUpgradeHelperRestoresPreSignOutPassword(t *testing.T, mode string, realServer bool) {
	t.Helper()
	for _, tool := range []string{"sh", "curl", "zip", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("helper fixture requires %s", tool)
		}
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		if _, err := exec.LookPath("shasum"); err != nil {
			t.Skip("helper fixture requires sha256sum or shasum")
		}
	}
	s, _ := passwordSite(t)
	control := t.TempDir()
	dropHealth := t.Name() == "TestUpgradeHelperRealServerHealthReadFailure"
	serverBinary := filepath.Join(control, "server")
	if realServer {
		args := []string{"build", "-o", serverBinary}
		if dropHealth {
			args = append(args, "-ldflags=-X=main.version=2.0.0")
		}
		args = append(args, ".")
		build := exec.Command("go", args...)
		if output, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build server: %v\n%s", err, output)
		}
		inventory, err := os.ReadFile("config/example.json")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(control, "inventory.json"), inventory, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"collectors.json", "owner-password.json"} {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(s.f.path), name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(control, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "tests/upgrade-restore-synthetic.sh", mode)
	cmd.Env = append(os.Environ(), "HD_REPRO_CONTROL="+control, "TMPDIR="+t.TempDir())
	if dropHealth {
		cmd.Env = append(cmd.Env, "HD_REPRO_DROP_HEALTH=1")
	}
	out, err := os.Create(filepath.Join(control, "output"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.Close() })
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Signal(os.Interrupt); _ = cmd.Wait() })
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(control, "candidate")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			b, _ := os.ReadFile(out.Name())
			t.Fatalf("candidate did not start: %s", b)
		}
		time.Sleep(100 * time.Millisecond)
	}
	path, err := os.ReadFile(filepath.Join(control, "work"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(strings.TrimSpace(string(path)), "data")
	openSite := func(dir string) *site {
		f, err := openFleet(dir, s.e)
		if err != nil {
			t.Fatal(err)
		}
		a, err := newAccess("127.0.0.1:8812", "", s.key)
		if err != nil {
			t.Fatal(err)
		}
		a.iterations = 1000
		server := httptest.NewUnstartedServer(a.wrap(handler(s.e, false, t.TempDir()), f))
		a.allowed[server.Listener.Addr().String()] = true
		server.Start()
		t.Cleanup(server.Close)
		return &site{t: t, a: a, e: s.e, f: f, url: server.URL, key: s.key}
	}
	var serverProcess *exec.Cmd
	var serverURL []byte
	if realServer {
		if err := os.Symlink(dir, filepath.Join(filepath.Dir(dir), "live")); err != nil {
			t.Fatal(err)
		}
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := listener.Addr().String()
		_ = listener.Close()
		serverURL = []byte("http://" + address)
		serverProcess = exec.Command(serverBinary, "server", "-listen", address, "-data", filepath.Dir(dir), "-config", filepath.Join(control, "inventory.json"), "-owner-secret-file", s.key)
	} else {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		serverProcess = exec.Command(executable, "-test.run=^TestUpgradeSignOutHTTPProcess$")
		serverProcess.Env = append(os.Environ(), "HD_REPRO_SERVER_DATA="+dir, "HD_REPRO_SERVER_CONTROL="+control, "HD_REPRO_SERVER_KEY="+s.key)
	}
	serverProcess.Stdout, serverProcess.Stderr = out, out
	if err := serverProcess.Start(); err != nil {
		t.Fatal(err)
	}
	serverDone := make(chan error, 1)
	serverReaped := make(chan struct{})
	go func() {
		defer close(serverReaped)
		err := serverProcess.Wait()
		if realServer {
			_ = os.WriteFile(filepath.Join(filepath.Dir(dir), "candidate-exited"), nil, 0600)
		}
		serverDone <- err
	}()
	t.Cleanup(func() { _ = serverProcess.Process.Kill(); <-serverReaped })
	if realServer {
		if err := os.WriteFile(filepath.Join(filepath.Dir(dir), "candidate-pid"), []byte(strconv.Itoa(serverProcess.Process.Pid)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	deadline = time.Now().Add(15 * time.Second)
	for {
		if realServer {
			client := &http.Client{Timeout: time.Second}
			if res, err := client.Get(string(serverURL) + "/login"); err == nil {
				res.Body.Close()
				if res.StatusCode == 200 {
					break
				}
			}
		} else {
			serverURL, err = os.ReadFile(filepath.Join(control, "server-url"))
			if err == nil && len(serverURL) != 0 {
				break
			}
		}
		if time.Now().After(deadline) {
			b, _ := os.ReadFile(out.Name())
			t.Fatalf("HTTP process did not start: %s", b)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if realServer {
		work := filepath.Dir(dir)
		if err := os.WriteFile(filepath.Join(work, "candidate-url.tmp"), serverURL, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(work, "candidate-url.tmp"), filepath.Join(work, "candidate-url")); err != nil {
			t.Fatal(err)
		}
		deadline = time.Now().Add(5 * time.Second)
		for {
			body, err := os.ReadFile(filepath.Join(work, "candidate-probe"))
			if err == nil {
				var report struct {
					Version string `json:"version"`
					Owned   bool   `json:"owned"`
				}
				if err := json.Unmarshal(body, &report); err != nil || report.Version == "" || (report.Version == "2.0.0") != dropHealth || !report.Owned {
					t.Fatalf("unexpected candidate version response: %s (%v)", body, err)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("helper did not probe the built server")
			}
			time.Sleep(50 * time.Millisecond)
		}
		if dropHealth {
			deadline = time.Now().Add(5 * time.Second)
			for {
				body, err := os.ReadFile(filepath.Join(work, "candidate-health"))
				if err == nil {
					var report struct {
						Owned bool `json:"owned"`
					}
					if err := json.Unmarshal(body, &report); err != nil || !report.Owned {
						t.Fatalf("unexpected candidate health: %s (%v)", body, err)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("helper did not probe candidate health")
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
	}
	candidate := &site{t: t, url: string(serverURL)}
	owner := candidate.browser()
	if code, _ := owner.password("owner", testPassword, ""); code != 303 {
		t.Fatal("fixture login", code)
	}
	_, page := owner.do("GET", "/owner/sessions", nil)
	if code, _ := owner.do("POST", "/owner/revoke", url.Values{"csrf": {owner.match(page, `name="csrf" value="([^"]+)"`)}}); code != 303 {
		t.Fatal("fixture sign-out", code)
	}
	if code, _ := candidate.browser().password("owner", testPassword, ""); code == 303 {
		t.Fatal("password accepted after sign-out")
	}
	if !realServer {
		if err := os.WriteFile(filepath.Join(control, "server-stop"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := <-serverDone; err != nil {
			b, _ := os.ReadFile(out.Name())
			t.Fatalf("HTTP process: %v\n%s", err, b)
		}
	}
	if err := os.WriteFile(filepath.Join(control, "continue"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		b, _ := os.ReadFile(out.Name())
		t.Fatalf("helper fixture: %v\n%s", err, b)
	}
	if realServer {
		if err := <-serverDone; err != nil {
			b, _ := os.ReadFile(out.Name())
			t.Fatalf("HTTP process: %v\n%s", err, b)
		}
	}
	var restored *site
	if realServer {
		extra, err := os.ReadFile(filepath.Join(control, "restored-data", "fixture-extra", "value"))
		if err != nil || string(extra) != "retained-fixture-data\n" {
			t.Fatalf("restored fixture data: %q (%v)", extra, err)
		}
		root := filepath.Join(control, "reopened")
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(control, "restored-data"), filepath.Join(root, "live")); err != nil {
			t.Fatal(err)
		}
		address := strings.TrimPrefix(string(serverURL), "http://")
		reopened := exec.Command(serverBinary, "server", "-listen", address, "-data", root, "-config", filepath.Join(control, "inventory.json"), "-owner-secret-file", s.key)
		reopened.Stdout, reopened.Stderr = out, out
		if err := reopened.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = reopened.Process.Kill(); _ = reopened.Wait() })
		deadline = time.Now().Add(15 * time.Second)
		for {
			client := &http.Client{Timeout: time.Second}
			if res, err := client.Get(string(serverURL) + "/login"); err == nil {
				res.Body.Close()
				if res.StatusCode == 200 {
					break
				}
			}
			if time.Now().After(deadline) {
				b, _ := os.ReadFile(out.Name())
				t.Fatalf("restored server did not start: %s", b)
			}
			time.Sleep(50 * time.Millisecond)
		}
		restored = &site{t: t, url: string(serverURL)}
	} else {
		restored = openSite(control)
	}
	if code, _ := restored.browser().password("owner", testPassword, ""); code != 303 {
		t.Fatal("old password did not return after helper restore", code)
	}
}

// The stored record and the password file together keep "Sign out everywhere"
// in effect across a restart, a rollback and an upgrade, so both are given here
// as stored: neither is written from the structs that read it.
func TestContractSignOutRecord(t *testing.T) {
	var cases []struct {
		Name     string
		Record   json.RawMessage
		Password json.RawMessage
		Usable   bool
		Saved    int
	}
	contractCases(t, "server/sign-out-record.json", &cases)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "collectors.json"), c.Record, 0600); err != nil {
				t.Fatal(err)
			}
			read := func() *fleet {
				f, err := openFleet(dir, nil)
				if err != nil {
					t.Fatal(err)
				}
				p, err := usablePassword(f)
				if err != nil || (p != nil) != c.Usable {
					t.Fatalf("usable %v, want %v (%v)", p != nil, c.Usable, err)
				}
				return f
			}
			if err := os.WriteFile(filepath.Join(dir, "owner-password.json"), c.Password, 0600); err != nil {
				t.Fatal(err)
			}
			f := read()
			if err := atomicJSON(f.path, f.state); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(f.path)
			if err != nil {
				t.Fatal(err)
			}
			var after map[string]any
			if err = json.Unmarshal(b, &after); err != nil {
				t.Fatal(err)
			}
			if got, _ := after["PasswordEpoch"].(float64); int(got) != c.Saved {
				t.Fatalf("saved epoch %v, want %d", after["PasswordEpoch"], c.Saved)
			}
			read()
		})
	}
}

func TestSignOutOldBackupAllowsPasswordLoginAfterReopen(t *testing.T) {
	s, owner := passwordSite(t)
	recordPath := s.f.path
	passwordPath := passwordPath(s.f)
	oldRecord, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	oldPassword, err := os.ReadFile(passwordPath)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := s.browser().password("owner", testPassword, ""); code != 303 {
		t.Fatal("fixture password sign-in failed", code)
	}
	owner.post("/owner/revoke")
	if code, _ := s.browser().password("owner", testPassword, ""); code == 303 {
		t.Fatal("password sign-in succeeded after sign-out everywhere")
	}
	// An old fleet record alone does not recreate the removed password file.
	if err := os.WriteFile(recordPath, oldRecord, 0600); err != nil {
		t.Fatal(err)
	}
	controlFleet, err := openFleet(filepath.Dir(recordPath), s.e)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := usablePassword(controlFleet); err != nil || p != nil {
		t.Fatalf("fleet-only restore revived password: %v, %v", p != nil, err)
	}
	// Restore the two files from the synthetic snapshot and reopen the fleet.
	for path, data := range map[string][]byte{recordPath: oldRecord, passwordPath: oldPassword} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	f, err := openFleet(filepath.Dir(recordPath), s.e)
	if err != nil {
		t.Fatal(err)
	}
	a, err := newAccess("127.0.0.1:8812", "", s.key)
	if err != nil {
		t.Fatal(err)
	}
	s.e.fleet = f
	server := httptest.NewUnstartedServer(a.wrap(handler(s.e, false, t.TempDir()), f))
	a.allowed[server.Listener.Addr().String()] = true
	server.Start()
	t.Cleanup(server.Close)
	restored := &site{t: t, a: a, e: s.e, f: f, url: server.URL, key: s.key}
	if code, _ := restored.browser().password("owner", testPassword, ""); code != 303 {
		t.Fatal("old password sign-in did not return after restore", code)
	}
}

// A whole-state restore can rewind both sides of the epoch comparison. This
// exercises synthetic files only; it does not establish a safe restore policy.
func TestSignOutOldBackupRestoresPasswordEligibility(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "collectors.json")
	password := filepath.Join(dir, "owner-password.json")
	oldRecord := []byte(`{"Claimed":1,"PasswordEpoch":1}`)
	oldPassword := []byte(`{"User":"owner","Salt":"c2FsdA==","Hash":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","Iterations":1000,"SetBy":"recovery key","Epoch":1}`)
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	eligible := func() bool {
		t.Helper()
		f, err := openFleet(dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		p, err := usablePassword(f)
		if err != nil {
			t.Fatal(err)
		}
		return p != nil
	}
	write(record, oldRecord)
	write(password, oldPassword)
	if !eligible() {
		t.Fatal("fixture password should initially be eligible")
	}
	write(record, []byte(`{"Claimed":1,"PasswordEpoch":2}`))
	if eligible() {
		t.Fatal("newer sign-out epoch should reject old password")
	}
	// Model restoring both files from the earlier backup.
	write(record, oldRecord)
	write(password, oldPassword)
	if !eligible() {
		t.Fatal("old backup did not restore old password eligibility")
	}
}
