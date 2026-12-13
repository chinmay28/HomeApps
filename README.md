# HomeApps

**Every app on your home network, one tap away.** HomeApps is a launcher for
the self-hosted apps on your LAN: one home screen with every app on every
host, each with its own icon and a live health dot. On Android, an app opens
**full screen** inside HomeApps, and switching between apps is instant.

It finds the apps itself. Tap **Discover**, and HomeApps tries every port on a
host of your network and lists what answers like a web app; you tick the ones
you want. Any other web address (a router, a NAS, a site on the internet) can
be added by hand.

```
 phone ──▶ HomeApps (Go, :8686) ──▶ every port of a host     which ones serve a page
                    │
                    ├──────────────▶ each app's address        does it answer? (health)
                    ├──────────────▶ each app's web manifest   icon, theme colour
                    │
                    └── custom-apps.json                       the apps you picked
```

## Install

On any machine of your home network. The one that runs most of your apps is
simplest: it is the host Discover offers first.

```sh
curl -fsSL https://raw.githubusercontent.com/chinmay28/homeapps/main/scripts/quickstart.sh | sudo bash
```

Then open `http://<that machine>:8686`. `HOMEAPPS_PORT=9000` after `sudo` picks
another port.

Re-run the same command to upgrade. The new build is health-checked after it
starts, and the previous one comes back if it fails. `--uninstall` removes it,
its apps list included. The port is remembered in `/etc/homeapps.env`, the apps
in `/var/lib/homeapps/custom-apps.json`.

Upgrading from a version that read its apps from HostMan: those apps are no
longer listed, because nothing is read from HostMan any more. Run Discover once
per host to pick them again. Apps you had added by hand are kept.

### Deploy it with HostMan

HomeApps no longer reads anything from
[HostMan](https://github.com/chinmay28/hostman), but HostMan can still install
and update it like any other app. In HostMan, **Apps → add**:

| Field | Value |
|---|---|
| Name | `HomeApps` |
| Install command | `curl -fsSL https://raw.githubusercontent.com/chinmay28/homeapps/main/scripts/quickstart.sh \| sudo bash` |
| Uninstall command | the same, ending `sudo bash -s -- --uninstall` |
| Health check | HTTP, `http://{HOST}:8686/api/health` |

### Adding apps

**Discover** scans a host and offers what it finds:

1. Tap **Discover** on the Apps page (or beside a host on the Hosts page).
   The host HomeApps itself is on is filled in; type another name or address
   (`pi5.local`, `192.168.1.10`) to scan a different machine.
2. HomeApps tries all 65535 TCP ports of that host and asks each open one for
   its front page. A closed port answers at once, so a scan usually takes a
   few seconds; a host whose firewall drops packets silently can take a
   minute.
3. Every port that serves a page is listed with the page's title, ticked.
   Untick what you don't want and tap **Add**. Apps already on the launcher
   are shown as *added* and not offered again.

What counts as an app: a port that answers HTTP or HTTPS with an HTML page, a
login wall (401/403), or a redirect to somewhere you sign in. JSON APIs,
metrics endpoints, databases and anything that only redirects to another port
of the same host are left out. An app listening only on `127.0.0.1` is not
found, on purpose: a phone could not open it either. HomeApps never lists
itself.

Discovery only scans hosts on the home network: private addresses (10/8,
172.16/12, 192.168/16, IPv6 unique-local and link-local), loopback, and the
100.64/10 range of a tailnet. A name that resolves anywhere else is refused,
so HomeApps cannot be used to scan the internet. One scan runs at a time.

Anything else can be added by hand: tap **Add**, type an `http://` or
`https://` address and, optionally, a name. A bare `pi5.local:8080` means
`http://pi5.local:8080`. All apps open the same way: full screen on Android, a
new tab in a browser. They are kept on the HomeApps server, so every phone
sees the same list.

An app finds its own icon: from its web manifest, else the icons its page
links, else its `/favicon.ico` (tried even when the page itself asks for a
login). To give it a different one, tap **Edit** on the Apps page (or beside
the app on the Hosts page), tap the app, and choose a picture from the phone
or type a picture's address. HomeApps keeps a copy, so the picture need not
stay where it was. *Use the app's own* goes back to the found icon. The name,
the address and **Remove** are in the same dialog.

## Using it

- **Apps** is the icon grid, one section per host, the host HomeApps runs on
  first. A host is simply the host name in an app's address, so apps group
  themselves. Each tile has a dot: green when the app answers, amber when it
  doesn't, grey until it has been checked. Search matches app and host names, so `pi5 va` finds SAND Vault
  on pi5, and Enter opens the first match.
- **Hosts** lists each host with its apps, their addresses, ports and state,
  and a **Discover** button that scans that host for more.

### Health

HomeApps checks each app itself with one request to the app's address,
following redirects. The app is **up** when that ends in a 200. It also counts
as up when the answer is a login wall (401 or 403) or a redirect that leads
off somewhere to sign in: the app is running, it just wants to know who you
are. No answer, a 404 or a 5xx is **down**. Certificates are not verified, so
an app with a self-signed one is not marked down for it.

Checks run only while a launcher is open: each poll (every 15 seconds) hands
out the last answer and starts the next check, so an app that stops turns
amber within about half a minute, and nothing is polled overnight.
- In a **browser** (or the installed PWA), a tile opens the app in a new tab.
- In the **Android app**, a tile opens the app full screen in its own
  WebView. A small bubble floats over the app: drag it to either side, and
  tap it for Home, Reload, Open in browser, Close app, and the other running
  apps. Switching keeps each app exactly where you left it. It remembers
  several HomeApps servers (say, home and a second house): *Switch HomeApps
  server* on the Hosts page picks one or adds another. See
  [apps/android/README.md](apps/android/README.md).

Icons come from each app's own web manifest, the same icon it gets when
installed on its own. An app that declares none gets a two-letter tile in a
colour that is stable for its name.

## API

| Method | Path | |
|---|---|---|
| GET | `/api/health` | `{"app":"homeapps","status":"ok","version":"v2026.10.12"}` |
| POST | `/api/discover` | `{"host"}` → what a scan of that host found (see below). Adds nothing. 400 for a host that is not a name or address, cannot be found, or is not on the home network; 409 while another scan runs; 504 after two minutes. |
| GET | `/api/icons/{key}` | An app's icon, as learned from its manifest. |
| GET | `/api/custom-apps` | `{"apps": [{"id", "name", "url", "icon", "color", "custom_icon", "health"}]}`, by name. `health` is `up`, `down` or `unknown` (not checked yet). |
| POST | `/api/custom-apps` | `{"name", "url"}` → 201 and the app. 400 for an address that isn't http(s), 409 for one already listed. |
| PUT | `/api/custom-apps/{id}` | `{"name", "url"}` → 200 and the app. Its icon is kept. |
| DELETE | `/api/custom-apps/{id}` | 204. |
| GET | `/api/custom-apps/{id}/icon` | The icon someone gave the app; 404 when it has none. |
| PUT | `/api/custom-apps/{id}/icon` | `{"url"}` (a picture HomeApps fetches once and keeps) or `{"data", "type"?}` (the picture, base64; `type` only for SVG), at most 256 KiB → 200 and the app. |
| DELETE | `/api/custom-apps/{id}/icon` | Back to the app's own icon → 200 and the app. |

The apps live under `/api/custom-apps`, the path they had when they were the
hand-added ones beside HostMan's. An app's `custom_icon` is `true` when its
`icon` is one someone gave it. Every write, `/api/discover` included, takes
`application/json` only. There is no login, and that is what keeps a page on
another site from adding apps or starting a scan through a visitor's browser:
it can post a form here, but not JSON. App IDs start with `ca-`.

```json
{
  "host": "pi5.local",
  "open_ports": 6,
  "apps": [
    {"name": "SAND Vault", "url": "http://pi5.local:8123/", "port": 8123, "added": true},
    {"name": "pi5.local:9000", "url": "https://pi5.local:9000/", "port": 9000, "added": false}
  ]
}
```

`apps` is by port. `name` is the page's title, else `host:port`. `added` marks
an address already on the launcher. To add one, POST its `name` and `url` to
`/api/custom-apps`.

## Configuration

`homeapps serve` flags override environment variables, which override the
defaults:

| Flag | Env | Default |
|---|---|---|
| `--host` | `HOST` | `0.0.0.0` |
| `--port` | `PORT` | `8686` |
| `--data` | `HOMEAPPS_DATA` | systemd's `$STATE_DIRECTORY`, else `~/.config/homeapps`. Holds `custom-apps.json`. |
| `--web-dist` | `WEB_DIST` | embedded client |

There is no authentication. Like the apps it launches, HomeApps belongs on a
trusted network (LAN, Tailscale, VPN).

## Development

```sh
make test        # Go (-race), web client (node --test), Android shell logic (gradle)
make run         # serve with the web client read from disk
make build       # bin/homeapps: one static binary, client embedded
make android     # debug APK (needs the Android SDK)
make version     # the version this tree builds as
```

| Path | What it is |
|---|---|
| `server/internal/discover` | Discovery: which hosts may be scanned and what counts as an app (pure), and the port scanner |
| `server/internal/health` | Whether each app answers: the rule (pure) and a non-blocking cache of the last check |
| `server/internal/custom` | The apps on the launcher: address validation (pure) and the file-backed list |
| `server/internal/manifest` | Pure parsing of a page head and web manifest, icon choice, plus the fetch |
| `server/internal/branding` | Non-blocking icon/colour cache with refresh and retry |
| `server/internal/api` | HTTP: apps, discovery, icons, health |
| `server/internal/web` | The embedded client: hand-written HTML/CSS/ES modules, no build step |
| `web/` | Tests for the client's pure view logic |
| `apps/android` | The Android shell; `core/` is its pure logic, tested without the SDK |

Every merge to `main` is released automatically by
`.github/workflows/release.yml`; it can also be run from the Actions tab, or
by pushing a matching `v*` tag. It tests the commit, then publishes the
server binaries for arm64 and amd64 and the Android APK, each with a
`.sha256`. The APK is
release-signed when the `HOMEAPPS_KEYSTORE_*` secrets are set, and a debug
build otherwise.

The version is `vYEAR.MONTH.PATCH`, taken entirely from the commit being
built, as in CountRoster and the other sibling apps: YEAR.MONTH is the month
of the commit (its committer date, in UTC) and PATCH is the commit count. It
moves to a new month by itself; there is nothing to bump. `scripts/version.sh`
is the one place it is assembled.

The round mark at the top right is the developer badge the sibling apps carry;
tapping it shows it full screen for three seconds.

## License

AGPL-3.0. A modified HomeApps offered over a network must make its source
available (§13).
