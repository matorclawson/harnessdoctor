package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const claimUsage = "usage: harnessdoctor claim [--key FILE] [--server http://127.0.0.1:8812]"

// claimCommand is run by the administrator on the server host.
func claimCommand(args []string) error {
	fs := flag.NewFlagSet("claim", flag.ContinueOnError)
	fallback := ""
	if home, err := os.UserHomeDir(); err == nil {
		fallback = filepath.Join(home, ".config", "harnessdoctor", "owner.key")
	}
	key := fs.String("key", fallback, "the server's recovery key file, read and never sent")
	server := fs.String("server", defaultMonitor, "address the owner can open")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || !serverURL(*server) {
		return errors.New(claimUsage)
	}
	return claim(context.Background(), strings.TrimRight(*server, "/"), *key, os.Stdin, os.Stdout)
}

// claim proves possession of the recovery key, prints one link and takes the
// code the opened page shows.
func claim(ctx context.Context, server, keyFile string, in io.Reader, out io.Writer) error {
	return claimVia(ctx, server, server, keyFile, in, out)
}

// claimVia talks to server and prints a link at public.
func claimVia(ctx context.Context, server, public, keyFile string, in io.Reader, out io.Writer) error {
	key, err := os.ReadFile(keyFile)
	if err != nil {
		return fmt.Errorf("cannot read the recovery key. Run this as the server's user, or pass --key with the file the server was started with (%w)", err)
	}
	host, name := reporter()
	body, err := json.Marshal(map[string]any{"public": nil, "host": host, "user": name})
	if err != nil {
		return err
	}
	stamp, nonce := strconv.FormatInt(now(), 10), secret(16)
	proof := recoveryMAC(sha256.Sum256([]byte(strings.TrimSpace(string(key)))), stamp, nonce, body)
	var begun startReply
	status, err := handshakePost(ctx, server, startPath, body, map[string]string{"HD-Recovery": proof, "HD-Time": stamp, "HD-Nonce": nonce}, &begun)
	if err != nil {
		return nextAction(status, server, err)
	}
	fmt.Fprintf(out, "Open this link in your browser:\n  %s/login?claim=%s\nSelect Show my code, then paste that code here. The link expires in ten minutes.\n", public, begun.View)
	if _, err = confirmCodes(ctx, server, begun.Request, in, out); err != nil {
		return err
	}
	fmt.Fprintln(out, "Signed in. Continue in the browser.")
	return nil
}
