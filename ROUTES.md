# Routes

Every public URL path of the server, what draws it and what answers it. Paths name pages, sections and resources; a query only filters, sorts or searches. `routes_test.go` fails when a page is added to `web/app`, or a path to the router, without a row here.

`/health` is not a route of the server: the proxy in front of it serves the release's `health.json` there ([DEPLOYMENT.md](DEPLOYMENT.md#health-endpoint)).

A standalone monitor has no owner sign-in: it serves the pages and the read-only API, and each settings section shows the same view. A server with an owner secret renders the settings and device pages itself.

## Pages

| Canonical path | Redirects from | Frontend view | Backend handler |
| --- | --- | --- | --- |
| `/sessions` | `/`, `/index.html`, `/attention` | `web/app/sessions/page.tsx` | `pages.go` |
| `/sessions/{session-id}` | — | `web/app/session-detail/page.tsx` | `pages.go` |
| `/repositories` | — | `web/app/repositories/page.tsx` | `pages.go` |
| `/repositories/{repository}` | — | `web/app/repository-detail/page.tsx` | `pages.go` |
| `/repositories/{repository}/worktrees/{worktree-id}` | — | `web/app/worktree-detail/page.tsx` | `pages.go` |
| `/start` | — | `web/app/start/page.tsx` | `pages.go`, `handshake.go`, `access.go` |

## Settings

| Canonical path | Redirects from | Frontend view | Backend handler |
| --- | --- | --- | --- |
| `/settings/about` | `/settings` | `web/app/settings/page.tsx`, `password.go` | `devices.go`, `settings.go`, `pages.go`, `access.go` |
| `/settings/general` | `/settings?tab=general` | `web/app/settings/page.tsx`, `password.go` | `devices.go`, `settings.go`, `pages.go`, `access.go` |
| `/settings/updates` | `/settings?tab=updates` | `web/app/settings/page.tsx`, `password.go` | `devices.go`, `settings.go`, `pages.go`, `access.go` |
| `/settings/security` | `/settings?tab=security` | `web/app/settings/page.tsx`, `password.go` | `devices.go`, `settings.go`, `pages.go`, `access.go` |
| `/settings/updates/check` | — | — | `devices.go`, `updater.go` |
| `/settings/updates/upgrade` | — | — | `devices.go`, `settings.go`, `updater.go` |

## Owner pages

| Canonical path | Redirects from | Frontend view | Backend handler |
| --- | --- | --- | --- |
| `/account` | — | `password.go` | `access.go`, `devices.go`, `password.go` |
| `/account/password` | — | — | `access.go`, `devices.go`, `password.go` |
| `/account/activity` | — | — | `access.go`, `devices.go`, `password.go` |
| `/activity` | — | `password.go` | `access.go`, `devices.go`, `password.go` |
| `/devices` | — | `devicelist.go` | `access.go`, `devices.go`, `devicelist.go` |
| `/collectors` | — | `devicelist.go` | `access.go`, `devices.go`, `devicelist.go` |
| `/owner/sessions` | — | `devicelist.go` | `access.go`, `devices.go`, `devicelist.go` |
| `/collectors/revoke` | — | — | `access.go`, `fleet.go` |
| `/devices/add` | — | `devices.go` | `access.go`, `devices.go` |
| `/devices/add/{flow}` | — | `devices.go` | `access.go`, `devices.go` |
| `/devices/add/{flow}/{action}` | — | — | `access.go`, `devices.go` |
| `/devices/events` | — | — | `access.go`, `devices.go` |
| `/connect` | — | `devices.go` | `access.go`, `devices.go` |

## Sign-in

| Canonical path | Redirects from | Frontend view | Backend handler |
| --- | --- | --- | --- |
| `/login` | — | `handshake.go` | `access.go`, `handshake.go` |
| `/login/claim` | — | — | `access.go`, `handshake.go` |
| `/login/confirm` | — | `handshake.go` | `access.go`, `handshake.go` |
| `/login/password` | — | — | `access.go`, `password.go`, `handshake.go` |
| `/login/events` | — | — | `access.go`, `devices.go` |
| `/setup` | — | `ownersetup.go` | `access.go`, `ownersetup.go` |
| `/owner/logout` | — | — | `access.go` |
| `/owner/revoke` | — | — | `access.go` |

## API

| Canonical path | Redirects from | Frontend view | Backend handler |
| --- | --- | --- | --- |
| `/api/handshake/start` | — | — | `access.go`, `handshake.go` |
| `/api/handshake/finish` | — | — | `access.go`, `handshake.go` |
| `/api/collector/batch` | — | — | `access.go`, `fleet.go` |
| `/api/collector/status` | — | — | `access.go`, `fleet.go` |
| `/api/collector/activity` | — | — | `access.go`, `fleet.go`, `activity.go` |
| `/api/reader/board` | — | — | `access.go`, `reader.go` |
| `/api/health` | — | — | `main.go`, `access.go` |
| `/api/discovery` | — | — | `main.go` |
| `/api/sessions` | — | — | `main.go` |
| `/api/sessions/{id}` | — | — | `main.go` |
| `/api/seats` | — | — | `main.go` |
| `/api/seats/{id}` | — | — | `main.go` |
| `/api/repositories` | — | — | `main.go` |
| `/api/repositories/local` | — | — | `main.go` |
| `/api/github` | — | — | `main.go` |
| `/api/watch` | — | — | `main.go` |
| `/api/version` | — | — | `download.go` |
| `/health` | — | — | `scripts/package-release.sh` |

## Files

| Canonical path | Redirects from | Frontend view | Backend handler |
| --- | --- | --- | --- |
| `/install.sh` | — | — | `download.go` |
| `/download/{file}` | — | — | `download.go` |
| `/shell.css` | — | — | `access.go`, `shell.go` |
| `/_next/static/{file}` | — | — | `pages.go` |
| `/fonts/{file}` | — | — | `pages.go`, `access.go` |
| `/brand/{file}` | — | — | `pages.go` |
| `/mark.svg` | — | — | `pages.go` |
| `/nav-icons.svg` | — | — | `pages.go` |
