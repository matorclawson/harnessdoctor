package main

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

const pairingFixture = `{"Devices":{"a":{"Status":"approved"},"b":{"Status":"approved"},"c":{"Status":"revoked"}}}`

func pairingData(t *testing.T) (string, string) {
	t.Helper()
	data := t.TempDir()
	if err := os.Mkdir(filepath.Join(data, "live"), 0700); err != nil {
		t.Fatal(err)
	}
	return data, filepath.Join(data, "live", "collectors.json")
}

// A file only root can read, as a service account would try to point at.
func rootOnly() string {
	if runtime.GOOS == "darwin" {
		return "/etc/master.passwd"
	}
	return "/etc/shadow"
}

func TestCountPairings(t *testing.T) {
	data, record := pairingData(t)
	if n, err := countPairings(data); err != nil || n != 0 {
		t.Fatal("no record", n, err)
	}
	os.WriteFile(record, []byte(pairingFixture), 0600)
	before, _ := os.Getwd()
	if n, err := countPairings(data); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if after, _ := os.Getwd(); after != before {
		t.Fatal("working directory changed", after)
	}
}

func TestCountRefusesLinks(t *testing.T) {
	data, record := pairingData(t)
	if err := os.Symlink(rootOnly(), record); err != nil {
		t.Fatal(err)
	}
	if _, err := countPairings(data); err == nil {
		t.Fatal("followed a link at the record")
	}

	// Swapped in after the path was resolved, just before the open.
	data, record = pairingData(t)
	os.WriteFile(record, []byte(pairingFixture), 0600)
	beforePairingOpen = func() {
		os.Remove(record)
		os.Symlink(rootOnly(), record)
	}
	defer func() { beforePairingOpen = func() {} }()
	if _, err := countPairings(data); err == nil {
		t.Fatal("followed a link swapped in during the check")
	}
	beforePairingOpen = func() {}

	data, record = pairingData(t)
	other, otherRecord := pairingData(t)
	os.WriteFile(otherRecord, []byte(pairingFixture), 0600)
	os.Remove(filepath.Join(data, "live"))
	os.Symlink(filepath.Join(other, "live"), filepath.Join(data, "live"))
	if _, err := countPairings(data); err == nil {
		t.Fatal("followed a linked directory")
	}
}

func TestCountRefusesFIFOAndOversize(t *testing.T) {
	data, record := pairingData(t)
	if err := syscall.Mkfifo(record, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := countPairings(data); err == nil {
		t.Fatal("accepted a FIFO")
	}
	os.Remove(record)
	f, err := os.Create(record)
	if err != nil {
		t.Fatal(err)
	}
	err = f.Truncate(pairingLimit + 1)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = countPairings(data); err == nil {
		t.Fatal("accepted an oversized record")
	}
}
