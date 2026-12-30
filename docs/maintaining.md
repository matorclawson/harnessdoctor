# Maintaining Harnessdoctor

Rules a change has to meet. Read them before opening a pull request.

## Go and Rust

Harnessdoctor is being ported from Go to Rust, one row at a time; [rust/README.md](../rust/README.md) lists the rows.

- New features are written in Rust. A Go change is a bug fix and comes with a case in [contracts/v1](../contracts/v1/README.md).
- A row states its behaviour as contract cases first, which both implementations run, then ports it byte for byte.
- A process type moves to Rust only when all of its rows pass, and the Go one stays available to go back to.
- The web app stays in TypeScript.

## Commands and paths

- Harnessdoctor is one command, `harnessdoctor`. A change adds no other command to `PATH`; a new task is a subcommand of it.
- Services are named `ac.zeo.harnessdoctor.<service>`, and a change adds no new file path outside `ac.zeo` names.

Some existing names and paths are older than these rules, such as `harnessdoctor-upgrade`. They move in the Rust release, which has to keep reading the old place when the new one is empty.

## Web pages

- Judge a UI change against a crowded fleet, not a few sample rows. `make web && node scripts/seed-stress-fixtures.mjs` serves 1,040 made-up sessions and 90 repositories.
- Use the existing components and theme tokens rather than new ones. `make verify` checks the tokens.
- On the security page each setting is a row with its value, and changing it opens a dialog of its own.

## Checks and merging

- Run `make verify` before asking for review.
- Stage files by name. `go build .` leaves a `harnessdoctor` binary in the source root that git does not ignore; `make build` writes it to `bin/`.
- Do not run `harnessdoctor version` to find an installed version. There is no such command, and a word the program does not know starts a monitor.
- Pull requests are merged with a merge commit, never squashed.

Building, signing and publishing a release is in [DEPLOYMENT.md](../DEPLOYMENT.md).
