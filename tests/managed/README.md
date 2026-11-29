# Managed install test

Upgrades a real service from the previous release to the candidate, forces a rollback, and on Linux claims the server, pairs a collector and checks the generated systemd user unit.

**Run it only on a disposable machine, as root.** It creates a service, writes `/etc/harnessdoctor` and `/usr/local/bin/harnessdoctor-upgrade`, and on Linux adds a user, which it removes again; the run fails if that account remains.

It last passed on Linux before the macOS host check below was changed (sha256 `1bc8c845509a8ad12e34397e62a72abc3addd398920ca65351451e1530cccbae`), with the 0.4.3-rc.1 and 0.4.4-hotfix.1 release archives, in a disposable Ubuntu aarch64 guest with systemd. The macOS path has not been run since the browser steps changed.

The two versions are fixed in the script. Put these in one directory:

- `managed-test.sh`, `assert-restored-data.py` and `JOB.sha256` from here
- `harnessdoctor-0.4.3-rc.1.zip` and `PREVIOUS.sha256`, its `sha256sum` line
- `harnessdoctor-0.4.4-hotfix.1.zip` and `CANDIDATE.sha256`, its `sha256sum` line

On macOS, also put there a file `HOST` holding the `hostname -s` of the disposable machine; the script refuses to run elsewhere. The work directory is made under `/opt`, which must exist.

Then run `bash managed-test.sh /path/to/that/directory`. The guest needs `curl`, `unzip` and `python3`, plus `tmux` and `loginctl` for the user service.

Read every result line. A failed or skipped user service check prints `INCONCLUSIVE` or `SKIP` and does not fail the run.

`JOB.sha256` pins the two files: update it when either changes.
