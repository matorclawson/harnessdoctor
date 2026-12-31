# Harnessdoctor 0.7.0-alpha.10

Source candidate for real-time harness and local repository telemetry. Keep the existing installation authoritative. Production activation is blocked. This source archive contains no executable, release signature, signing key or deployment authorization.

The Rust server embeds the original exported TypeScript/React dashboard. One Cargo binary exposes both server and collector roles plus agent queries. Native Dostoevsky stores observations, repository changes and relay records. The demo runs in memory. Git, tmux, system utilities and some native dependencies are still required for their respective features.

Read COMPLIANCE.md for the current qualification decision. The earlier d719 handoff and tests/*-results.txt are historical evidence. Use docs/alpha10 for the new results. Start with OPERATOR.md and docs/commands.json for the agent interface. See ROUTES.md for HTTP dispatch, MIGRATION.md for data handling and COMPLIANCE.md for decisions, unresolved work and evidence. The checksums in SHA256SUMS inventory source files only.

Run make policy for static checks. Managed gates use make verify on a disposable runner with a pinned Rust toolchain, Node 24+, npm, Python with Playwright, Chromium, Git and OpenSSL. See scripts/gate.py for the lease, paths and test order. Supply CHROME if the browser is outside Playwright's normal location. Use a pre-provisioned dependency cache or an approved package mirror. Never run test fixtures against an operator inventory. A successful source test cannot authorize production.

## Go replacement review

The complete original file inventory is docs/go-migration.tsv. It identifies 77 product files, 98 test files, 14 dependency files and one build tool. Use docs/contracts.tsv to locate fixture references and tests/*-results.txt for actual execution. Follow MIGRATION.md for native historical telemetry conversion and OPERATOR.md for owner-approved collector and reader pairing. This candidate does not authorize a production cutover.
