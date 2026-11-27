# Managed install test

Upgrades a real service from the previous release to the candidate, forces a rollback, and on Linux claims the server, pairs a collector and checks the generated systemd user unit.

**Run it only on a disposable machine, as root, once.** It leaves the user it adds, with its lingering setting and paired profile, so a second run reports the user service check as `INCONCLUSIVE`. It creates a service, writes `/etc/harnessdoctor` and `/usr/local/bin/harnessdoctor-upgrade`, and on Linux adds a user.

It last passed on Linux against `31c27f405f00ba16c8e7fd83819ab3d6031fe239` (0.4.4-hotfix.1), in an Ubuntu 26.04 aarch64 LXD guest with systemd and only a loopback interface. The macOS path has not been run since the browser steps changed.

The two versions are fixed in the script. Put these in one directory:

- `managed-test.sh`, `assert-restored-data.py` and `JOB.sha256` from here
- `harnessdoctor-0.4.3-rc.1.zip` and `PREVIOUS.sha256`, its `sha256sum` line
- `harnessdoctor-0.4.4-hotfix.1.zip` and `CANDIDATE.sha256`, its `sha256sum` line

Then run `bash managed-test.sh /path/to/that/directory`. The guest needs `curl`, `unzip` and `python3`, plus `tmux` and `loginctl` for the user service.

Read every result line. A failed or skipped user service check prints `INCONCLUSIVE` or `SKIP` and does not fail the run.

`JOB.sha256` pins the two files: update it when either changes.
