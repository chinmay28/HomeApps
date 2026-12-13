// Pure view logic: apps in, HTML strings and summaries out. No DOM, no fetch,
// so it runs under `node --test` (web/view.test.mjs). Every value goes through
// esc(): names and URLs come from whoever added an app and from other apps'
// pages and manifests, not from us.
//
// The apps are /api/custom-apps' list. A host is not stored anywhere: it is
// the host name in an app's address, so apps group themselves. Each app's
// health is "up", "down" or "unknown" (not checked yet), from HomeApps' own
// check of the app's address.

const HEX = /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i

export function esc(s) {
  return String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c])
}

// Two letters for a tile without an icon: the initials of the first two
// words, where a camel-case word counts as several ("Thought Mesh" -> "TM",
// "CountRoster" -> "CR"), else the first two letters ("tickers" -> "Ti").
export function monogram(name) {
  let words = String(name || '?').trim().split(/[\s_-]+/).filter(Boolean)
  if (words.length === 1) words = words[0].split(/(?<=[a-z0-9])(?=[A-Z])/)
  if (words.length >= 2) return (words[0][0] + words[1][0]).toUpperCase()
  const w = words[0] || '?'
  return w[0].toUpperCase() + (w[1] || '').toLowerCase()
}

// A stable hue per name, so a monogram tile keeps its colour across reloads.
export function hue(name) {
  let h = 0
  for (const ch of String(name)) h = (h * 31 + ch.codePointAt(0)) >>> 0
  return h % 360
}

// The host an app lives on and the port it answers at, read from its address.
export function hostOf(url) {
  try {
    return new URL(url).hostname.replace(/^\[|\]$/g, '')
  } catch {
    return ''
  }
}

export function portOf(url) {
  try {
    const u = new URL(url)
    return Number(u.port) || (u.protocol === 'https:' ? 443 : 80)
  } catch {
    return 0
  }
}

// Apps grouped by host: the host the launcher itself is on first (selfHost,
// the page's own host name), then the rest by name. Apps keep their order.
export function groupByHost(apps, selfHost = '') {
  const groups = new Map()
  for (const app of apps || []) {
    const name = hostOf(app.url) || 'other'
    if (!groups.has(name)) groups.set(name, { name, apps: [] })
    groups.get(name).apps.push(app)
  }
  const self = String(selfHost).toLowerCase()
  return [...groups.values()].sort((a, b) => (b.name === self) - (a.name === self) || a.name.localeCompare(b.name))
}

function plural(n, word) {
  return `${n} ${n === 1 ? word : word + 's'}`
}

// The line under the title: how much there is and whether anything is wrong.
// Its dot is green only when every app answers, amber as soon as one doesn't.
export function summary(apps) {
  const list = apps || []
  if (list.length === 0) return { text: 'No apps yet', health: 'unknown' }
  const base = `${plural(list.length, 'app')} on ${plural(groupByHost(list).length, 'host')}`
  const down = list.filter((a) => a.health === 'down')
  if (down.length === 1) return { text: `${base} · ${down[0].name} not responding`, health: 'down' }
  if (down.length > 1) return { text: `${base} · ${down.length} not responding`, health: 'down' }
  if (list.every((a) => a.health === 'up')) return { text: `${base} · all healthy`, health: 'up' }
  return { text: base, health: 'unknown' }
}

// Search matches app or host names, every word anywhere, case-insensitively,
// so "pi5 va" finds SAND Vault on pi5.local.
export function filter(apps, query) {
  const words = String(query || '').toLowerCase().split(/\s+/).filter(Boolean)
  return (apps || []).filter((a) => {
    const hay = `${a.name} ${hostOf(a.url)}`.toLowerCase()
    return words.every((w) => hay.includes(w))
  })
}

// What someone typed into the address field, made into the absolute URL the
// server wants: "pi5.local:8080" means http://pi5.local:8080, the way a
// browser's address bar reads it. Anything with a scheme ("https://…",
// "javascript:…", but not the "host:port" of a bare address) is left for the
// server to accept or refuse.
export function normalizeAddress(input) {
  const s = String(input || '').trim()
  if (s === '' || /^[a-z][a-z0-9+.-]*:(?!\d)/i.test(s)) return s
  return 'http://' + s.replace(/^\/+/, '')
}

const HEALTH = { up: 'healthy', down: 'not responding', unknown: 'not checked yet' }
const healthOf = (app) => (HEALTH[app.health] ? app.health : 'unknown')

// An app's icon: its picture when it has one, else its monogram tile, with
// its health dot when the app has a health (a scan's finds and the dialog's
// preview don't). small is the row size on the Hosts page and in the dialogs.
export function iconHTML(app, small) {
  const cls = small ? ' icon--sm' : ''
  const dot = app.health ? `<span class="dot dot--${healthOf(app)}"></span>` : ''
  if (app.icon) {
    const bg = HEX.test(app.color || '') ? ` style="--tile-bg:${app.color}"` : ''
    return `<span class="icon icon--img${cls}"${bg}><img src="${esc(app.icon)}" alt="" loading="lazy">${dot}</span>`
  }
  return `<span class="icon${cls}" style="--hue:${hue(app.name)}" aria-hidden="true">${esc(monogram(app.name))}${dot}</span>`
}

function tileHTML(app) {
  const label = app.health ? `${app.name}, ${HEALTH[healthOf(app)]}` : app.name
  return `<a class="tile" href="${esc(app.url)}" data-app="${esc(app.id)}" target="_blank" rel="noopener"
    aria-label="${esc(label)}">${iconHTML(app, false)}<span class="tile__name">${esc(app.name)}</span></a>`
}

// An app's tile while the grid is being edited: tapping it opens the edit
// dialog instead of the app.
function editTileHTML(app) {
  return `<button type="button" class="tile tile--edit" data-action="edit-app" data-id="${esc(app.id)}"
    aria-label="${esc(`Edit ${app.name}`)}">${iconHTML(app, false)}<span class="tile__name">${esc(app.name)}</span></button>`
}

const addButton = (label) => `<button type="button" class="link" data-action="add-app">${label}</button>`

// A button that opens the discover dialog. With a host it scans that host at
// once; without, it asks which.
const discoverButton = (label, host = '') =>
  `<button type="button" class="link" data-action="discover"${host ? ` data-host="${esc(host)}"` : ''}>${label}</button>`

// The apps grid, one section per host. editing turns the tiles into edit
// buttons. selfHost is the host the launcher is on: the one to scan first.
export function appsHTML(apps, query, editing = false, selfHost = '') {
  const shown = groupByHost(filter(apps, query), selfHost)
  if (shown.length === 0) {
    if (query) return `<p class="empty">Nothing matches “${esc(query)}”.</p>`
    const scan = selfHost ? discoverButton(`Discover the apps on ${esc(selfHost)}`, selfHost) : discoverButton('Discover the apps on a host')
    return `<p class="empty">No apps yet.<br>${scan},<br>or ${addButton('add any web address')} yourself.</p>`
  }
  const toggle = `<button type="button" class="link" data-action="toggle-edit" aria-pressed="${editing}">${editing ? 'Done' : 'Edit'}</button>`
  const actions = `<span class="section__actions">${toggle}${editing ? '' : addButton('Add') + discoverButton('Discover')}</span>`
  const hint = editing ? '<p class="section__hint">Tap an app to change its name, address or icon, or to remove it.</p>' : ''
  return shown.map((h, i) => `<section class="section"><div class="section__head"><h2>${esc(h.name)}${countHTML(h.apps)}</h2>${i === 0 ? actions : ''}</div>${i === 0 ? hint : ''}
      <div class="grid">${h.apps.map(editing ? editTileHTML : tileHTML).join('')}</div></section>`).join('') +
    (query ? '' : `<p class="about">${discoverButton('Discover apps on a host')}<br>or ${addButton('add any web address')}.</p>`)
}

// How many of a host's apps answer, beside its name: green when all do, amber
// when one doesn't, plain while some are still unchecked.
function countHTML(apps) {
  const up = apps.filter((a) => a.health === 'up').length
  const cls = up === apps.length ? ' section__count--ok' : apps.some((a) => a.health === 'down') ? ' section__count--bad' : ''
  return ` <span class="section__count${cls}">${up} of ${apps.length} healthy</span>`
}

// The Hosts page: each host as a card with its apps as rows, each with its
// state, port and an Edit button, and a button that scans the host for more.
export function hostsHTML(apps, version, canChangeServer = false, selfHost = '') {
  const cards = groupByHost(apps, selfHost).map((h) => {
    const rows = h.apps.map((a) => `<div class="row"><a class="row__link" href="${esc(a.url)}" data-app="${esc(a.id)}" target="_blank" rel="noopener">${iconHTML(a, true)}
      <span class="row__text"><span class="row__name">${esc(a.name)}</span><span class="row__sub${a.health === 'down' ? ' row__sub--down' : ''}">${a.health === 'down' ? 'Not responding · ' : ''}${esc(a.url)}</span></span>
      <span class="row__port">:${esc(portOf(a.url))}</span><span class="dot dot--${healthOf(a)}"></span></a>
      <button type="button" class="link" data-action="edit-app" data-id="${esc(a.id)}">Edit</button></div>`).join('')
    return `<section class="card"><div class="card__head"><div><h2>${esc(h.name)}</h2>
      <span class="card__meta">${plural(h.apps.length, 'app')} ·${countHTML(h.apps)}</span></div>${discoverButton('Discover', h.name)}</div>${rows}</section>`
  }).join('')
  const about = `<p class="about">HomeApps ${esc(version || '')}<br>${discoverButton('Discover apps on another host')} · ${addButton('add an address')}${canChangeServer ? '<br><a href="#" data-action="change-server">Switch HomeApps server</a>' : ''}</p>`
  return (cards || `<p class="empty">No hosts yet.<br>A host appears here once one of its apps is added.</p>`) + about
}

// What a scan found, as a list to pick from: every new app ticked, the ones
// already on the launcher shown but not offered. result is /api/discover's
// body. A checkbox's value is the app's index in result.apps.
export function discoverHTML(result) {
  const apps = result?.apps || []
  const host = esc(result?.host || 'that host')
  if (apps.length === 0) {
    return `<p class="pick__note">${result?.open_ports ? `${plural(result.open_ports, 'open port')} on ${host}, but none of them serves a page.` : `Nothing is listening on ${host}. Is it switched on, and is that its name?`}</p>`
  }
  const fresh = apps.filter((a) => !a.added).length
  const note = fresh === 0 ? `Every app found on ${host} is already here.` : `Found ${plural(fresh, 'new app')} on ${host}. Untick any you don't want.`
  const rows = apps.map((a, i) => `<label class="pick${a.added ? ' pick--added' : ''}"><input type="checkbox" name="pick" value="${i}"${a.added ? ' disabled' : ' checked'}>${iconHTML(a, true)}
      <span class="row__text"><span class="row__name">${esc(a.name)}</span><span class="row__sub">${esc(a.url)}</span></span>${a.added ? '<span class="pick__chip">added</span>' : ''}</label>`).join('')
  return `<p class="pick__note">${note}</p><div class="pick__list">${rows}</div>`
}

// The drafts to post for the ticked rows of discoverHTML: picked is the
// checked checkboxes' values. An app already added is never sent again.
export function discoverPicks(result, picked) {
  const apps = result?.apps || []
  return [...new Set(picked || [])].map((i) => apps[Number(i)]).filter((a) => a && !a.added).map((a) => ({ name: a.name, url: a.url }))
}

// The request that applies an icon change from the edit dialog, or null when
// there is none. change is null (untouched), {kind: 'auto'} (back to the
// app's own icon), {kind: 'url', url} (a picture's address, which HomeApps
// fetches and keeps) or {kind: 'image', dataURL} (a picked picture).
export function iconRequest(change) {
  if (!change) return null
  if (change.kind === 'auto') return { method: 'DELETE' }
  if (change.kind === 'url') return { method: 'PUT', body: { url: change.url } }
  if (change.kind === 'image') {
    const m = /^data:([^;,]+)?(?:;[^,]*)?;base64,(.*)$/s.exec(change.dataURL || '')
    if (!m) return null
    return { method: 'PUT', body: m[1] ? { data: m[2], type: m[1] } : { data: m[2] } }
  }
  return null
}
