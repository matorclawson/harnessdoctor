# Harnessdoctor 0.7.0-alpha.10 route register

Rust functions below live in rust/crates/engine/src/server.rs. The GET fallback is read. It validates Host, handles login and dispatches page views through page. React files live under web/app, with document.tsx mounting the original board and management views. Trailing slashes normalize. Query parameters filter data or advance a cursor. Tabs use paths.

| GET | Implementation |
|---|---|
| / | read → /sessions or sign-in |
| /index.html | read → /sessions or sign-in |
| /sessions | page → board.tsx |
| /sessions/{id} | page → board.tsx session detail |
| /attention | page → board.tsx filtered view |
| /repositories | page → repositories.tsx |
| /repositories/{repository} | page → repositories.tsx detail, including owner/name |
| /repositories/{repository}/worktrees/{id} | page → repositories.tsx worktree |
| /start | page → start-guide.tsx |
| /settings | page → owner.tsx |
| /settings/about | page → owner.tsx build information |
| /settings/general | page → owner.tsx scan settings |
| /settings/security | page → owner.tsx access management |
| /settings/updates | page → owner.tsx verification and blocked deployment controls |
| /account | page → /settings/security |
| /account/password | page → /settings/security |
| /devices | page → owner.tsx devices |
| /devices/add | page → owner.tsx PairDevice approval or manual provisioning |
| /collectors | page → owner.tsx devices |
| /connect | page → owner.tsx devices |
| /setup | read → page → owner.tsx local bootstrap |
| /login | read → page → owner.tsx |
| /login/reset | read → configured OpenPassword recovery or local guidance |
| /login/openpassword | read → oidc.rs authorization |
| /login/callback | read → oidc.rs exchange and auth.rs session |
| /api/stream | read → SSE, explicit discontinuity event on gaps |
| /api/watch | read → retained changes, 409 ahead, 410 expired, 503 unreadable |
| /api/activity | read → activity.rs current owner-only excerpts |
| /api/health | read → health |
| /api/snapshot | read → history.rs snapshot |
| /api/sessions | read → rows and cursor |
| /api/sessions/{id} | read → details |
| /api/seats | read → compatibility rows |
| /api/seats/{id} | read → compatibility detail |
| /api/repositories | read → inventory or after long poll |
| /api/github | read → github.rs owner polling results |
| /api/version | read → package version |
| /api/discovery | read → agent.rs catalog |
| /api/owner | read → auth.rs info and device status |

| POST | Implementation |
|---|---|
| /api/owner/setup | change → auth.rs setup |
| /api/handshake/start | pair → pairing.rs request creation |
| /api/handshake/finish | pair → pairing.rs signature and response validation |
| /api/owner/pair-review | pair → pairing.rs owner review |
| /api/owner/pair-approve | pair → pairing.rs key confirmation |
| /api/owner/activity | change → activity.rs clear or enable volatile sharing |
| /api/collector/activity | ingest → activity.rs signed grant and line replacement |
| /api/owner/login | change → auth.rs login |
| /api/owner/password | change → auth.rs password |
| /api/owner/logout | change → auth.rs logout |
| /api/owner/logout-all | change → auth.rs logout-all |
| /api/owner/revoke | change → relay.rs revoke |
| /api/owner/verify-update | change → release.rs verify |
| /api/collector/batch | ingest → relay.rs Fleet, receiver only |
| /api/collector/status | ingest → relay.rs Fleet, receiver only |
| /api/reader/board | ingest → relay.rs Fleet, receiver only |

Static files are exact matches from rust/crates/engine/build.rs under the Next export, including /sessions/index.html (unpopulated shell), /brand/* and /_next/static/*. No arbitrary host file serving. The old Go handshake, passkey, activity and upgrade mutation protocols are unsupported. Device aliases open the owner screen. Only explicit approval completes the browser step.
