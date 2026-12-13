//go:build darwin || linux

package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestUnixHookPeerReportsKernelCredentials(t *testing.T) {
	if path := os.Getenv("HD_TEST_HOOK_PEER_SOCKET"); path != "" {
		conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		var ack [1]byte
		if _, err := conn.Read(ack[:]); err != nil {
			t.Fatal(err)
		}
		return
	}
	if _, err := unixHookPeer(nil); err == nil {
		t.Fatal("nil connection accepted")
	}
	dir, err := os.MkdirTemp("", "hp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "s"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.DialUnix("unix", nil, listener.Addr().(*net.UnixAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	peer, err := unixHookPeer(server)
	wantSource := "darwin-socket-last-pid"
	if runtime.GOOS == "linux" {
		wantSource = "linux-connection-credentials"
	}
	if err != nil || peer.ReportedPID != os.Getpid() || peer.CachedUID != uint32(os.Geteuid()) || peer.PIDProvenance != wantSource {
		t.Fatalf("unexpected peer: %+v, %v", peer, err)
	}
	server.Close()
	if _, err := unixHookPeer(server); err == nil {
		t.Fatal("closed connection accepted")
	}
	child := exec.Command(os.Args[0], "-test.run=^TestUnixHookPeerReportsKernelCredentials$")
	child.Env = append(os.Environ(), "HD_TEST_HOOK_PEER_SOCKET="+filepath.Join(dir, "s"))
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	childDone := false
	t.Cleanup(func() {
		if !childDone {
			child.Process.Kill()
			child.Wait()
		}
	})
	if err := listener.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	fromChild, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer fromChild.Close()
	peer, err = unixHookPeer(fromChild)
	if err != nil || peer.ReportedPID != child.Process.Pid || peer.CachedUID != uint32(os.Geteuid()) || peer.PIDProvenance != wantSource {
		t.Fatalf("unexpected child peer: %+v, %v", peer, err)
	}
	if _, err := fromChild.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	err = child.Wait()
	childDone = true
	if err != nil {
		t.Fatal(err)
	}
}
