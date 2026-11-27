package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// A service's PATH rarely holds gh, so the server settles one program to run at
// startup and says in its health report when there is none.

// ghBinary is set once, before anything runs gh.
var ghBinary = "gh"

// ghUnusable is a name on no PATH, so that running it reports gh as unavailable.
const ghUnusable = "harnessdoctor-no-usable-gh"

// settleGH returns the gh to run: the inventory's ghPath, or else the one on the
// service's PATH. problem is empty when it runs. A token is handed to this
// program, so a configured path must be absolute and writable by its owner only.
// A refused ghPath is not replaced by another gh.
func settleGH(ctx context.Context, configured string) (path, problem string) {
	refuse := func(why string) (string, string) {
		return ghUnusable, "GitHub facts are unavailable: " + why
	}
	path = configured
	if path == "" {
		found, err := exec.LookPath("gh")
		if err != nil {
			return refuse("gh is not on the service's PATH. Set ghPath in the server inventory to its absolute path and restart.")
		}
		path = found
	} else {
		if !filepath.IsAbs(path) {
			return refuse("ghPath must be an absolute path: " + path)
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			return refuse("ghPath is not an executable file this account can see: " + path)
		}
		if info.Mode().Perm()&0022 != 0 {
			return refuse("ghPath is writable by group or others: " + path)
		}
	}
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := exec.CommandContext(c, path, "--version").Run(); err != nil {
		return refuse(path + " does not run as this account (" + err.Error() + ")")
	}
	return path, ""
}
