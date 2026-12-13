# Working in this repository

HomeApps is a launcher for the self-hosted apps on a home network: a Go server
(`server/`) that discovers the apps a host is serving (it scans the host's
ports), keeps the ones a person picks, and serves a hand-written web client,
plus an Android shell (`apps/android`) that opens each app full
screen in its own WebView. `README.md` has the overview and the API.

## Commands

```bash
make test            # go test -race · node --test web/*.test.mjs · gradle test in apps/android/core
make vet             # go vet + gofmt check
make run             # serve with the client read from disk
make build           # bin/homeapps
make android         # debug APK (needs the Android SDK)
```

## Rules that shape changes

- **The apps list is the only state, and a person fills it.** HomeApps keeps
  no database: one JSON file in the data directory (`server/internal/custom`,
  written atomically; it and `/api/custom-apps` keep the name from when
  HostMan listed the rest). Nothing is read from HostMan any more. Discovery
  (`server/internal/discover`) only reports what a host serves; it never adds.
  A host is not stored: it is the host name in an app's address.
- **Discovery stays on the home network.** There is no login, so
  `/api/discover` must not be a port scanner for the internet: `discover.Private`
  decides what may be scanned, the address is resolved once and that address
  is what gets dialled, redirects are followed only on the same host, and one
  scan runs at a time. Keep all four.
- **Health is HomeApps' own check, and never on the request path.**
  `health.Judge` is the rule (200 is up; so are 401, 403 and an unfollowed
  redirect; everything else is down). `health.Cache.Lookup` answers at once
  with the last result and refreshes in the background, as `branding` does;
  checks start only from `GET /api/custom-apps`, so nothing is polled while
  no launcher is open.
- **Small, pure, tested components.** `discover.CleanHost`/`Private`/`Classify`,
  `health.Judge`, `custom.Clean`/`CleanImage`, `manifest` (parsing), `web/assets/view.js` and
  everything in `apps/android/core` are pure functions with table-driven
  tests. Keep logic there. The HTTP handlers, `app.js` and the Android `app/`
  module are glue.
- **The wire contract is `/api/custom-apps` and `/api/discover`.** Snake_case,
  explicit `[]` and `null`, `{"error": …}` bodies. `api_test.go` pins it;
  change it together with `view.js` and `app.js`. Writes, a scan included,
  take `application/json` only: with no login, that is the CSRF guard.
- **The bridge is input.** `window.HomeAppsNative.open(id, name, url, color,
  icon)` is reachable from JavaScript. `LaunchedApp.from` validates every
  argument, and the shell honours calls only from the configured server's
  origin. Keep both.
- **Monogram tiles match everywhere.** `view.js` `monogram()`/`hue()` and
  `core` `LaunchedApp.monogramOf`/`Tile` are the same rules. `TileTest` pins
  the hue against values printed by `view.js`.
- **No front-end build step, no Go dependencies.** The client is ES modules
  embedded with `go:embed`. The server is stdlib only and builds with
  `CGO_ENABLED=0` for a Raspberry Pi.
- **The service worker never touches `/api`.**

## Version

`vYEAR.MONTH.PATCH`, all from the commit being built, the scheme CountRoster
and the other sibling apps use: YEAR.MONTH is HEAD's committer date in UTC and
PATCH is the commit count. There is nothing to bump, and it is never the build
clock. `scripts/version.sh` is the one place it is assembled (`--ldflags`
prints the `-X` flags every Go build stamps with); an unstamped `go build`
reads YEAR.MONTH from the commit time Go embeds and reports patch 0. The count
needs the full commit graph, so never `--depth 1` anything that feeds a build.
Don't assert the literal version in tests.

## Developer badge

The round mark in the header (`dev-badge.png`, full screen for three seconds
on a tap as `dev-badge-full.png`) is the same artwork, keyframes and timing as
CountRoster's. Change it there first, then copy.

## Commits

Sign off every commit (`git commit -s`), as in the sibling repositories.
