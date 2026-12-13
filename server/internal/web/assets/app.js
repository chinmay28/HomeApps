// DOM glue: polling, routing, search, opening apps, the add/edit dialog, the
// discover dialog and the developer badge. The rendering rules are in view.js.
//
// Opening an app: inside the Android shell, window.HomeAppsNative exists and
// takes over — the app opens full screen in its own WebView that stays warm
// for instant switching. In a browser the tile is an ordinary link to a new
// tab, so long-press and middle-click behave as they should.
import { appsHTML, discoverHTML, discoverPicks, hostsHTML, iconHTML, iconRequest, normalizeAddress, summary } from './view.js'

const POLL_MS = 15000
// After a save, look again soon: the server fetches a new address's own icon
// in the background, and it is usually there within a few seconds.
const SOON_MS = 3000
// A picked picture is shrunk to this many pixels square before it is sent.
const ICON_PX = 192
// How long the developer badge stays up; the dev-flash animations in app.css
// run on the same clock.
const DEV_FLASH_MS = 3000
const APPS_KEY = 'homeapps.custom'
// The host the launcher was opened at: its apps come first, and it is the
// host discovery offers to scan.
const SELF_HOST = location.hostname.replace(/^\[|\]$/g, '')

const $ = (id) => document.getElementById(id)
const view = $('view')
const search = $('search')

const state = {
  apps: readStored(APPS_KEY), // null until the first answer, or the last list we had
  version: '',
  error: '',
  editingApps: false, // the Apps page is in edit mode
}

function readStored(key) {
  try {
    return JSON.parse(localStorage.getItem(key)) || null
  } catch {
    return null
  }
}

function store(key, value) {
  try {
    localStorage.setItem(key, JSON.stringify(value))
  } catch {
    // Private mode or full storage: the launcher still works, just not offline.
  }
}

function route() {
  return location.hash === '#/hosts' ? 'hosts' : 'apps'
}

function render() {
  const tab = route()
  for (const a of document.querySelectorAll('.tabs__tab')) {
    if (a.dataset.tab === tab) a.setAttribute('aria-current', 'page')
    else a.removeAttribute('aria-current')
  }
  $('title').textContent = tab === 'hosts' ? 'Hosts' : 'Home'
  $('search-wrap').hidden = tab !== 'apps'

  const banner = $('banner')
  banner.hidden = !state.error
  banner.textContent = state.error ? `${state.error}${state.apps ? ' Showing the last list we had.' : ''}` : ''

  if (!state.apps) {
    $('summary').innerHTML = '<span class="dot dot--unknown"></span>Loading…'
    view.innerHTML = state.error ? '' : '<p class="empty">Loading…</p>'
    return
  }
  const s = summary(state.apps)
  $('summary').innerHTML = `<span class="dot dot--${s.health}"></span>`
  $('summary').append(s.text)
  if (state.apps.length === 0) state.editingApps = false
  view.innerHTML = tab === 'hosts'
    ? hostsHTML(state.apps, state.version, Boolean(window.HomeAppsNative?.changeServer), SELF_HOST)
    : appsHTML(state.apps, search.value, state.editingApps, SELF_HOST)
}

// api returns the body of a 2xx answer and throws the server's own words
// otherwise.
async function api(path, init) {
  const res = await fetch(path, { cache: 'no-store', ...init })
  const body = res.status === 204 ? null : await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(body?.error || `HomeApps answered ${res.status}.`)
  return body
}

function describe(err) {
  return err instanceof TypeError ? "Can't reach HomeApps." : String(err.message || err)
}

async function refresh() {
  try {
    state.apps = (await api('/api/custom-apps')).apps
    store(APPS_KEY, state.apps)
    state.error = ''
  } catch (err) {
    state.error = describe(err)
  }
  render()
}

async function loadVersion() {
  try {
    state.version = (await (await fetch('/api/health')).json()).version || ''
  } catch {
    // Shown on the Hosts page only; leaving it blank is fine.
  }
}

function openApp(id) {
  const app = (state.apps || []).find((a) => a.id === id)
  const native = window.HomeAppsNative
  if (!app || !native || typeof native.open !== 'function') return false
  // Positional strings: the shell's @JavascriptInterface takes them as-is,
  // with no JSON to parse on the other side. It validates every one.
  native.open(app.id, app.name, app.url, app.color || '', app.icon ? new URL(app.icon, location.href).href : '')
  return true
}

// The add/edit dialog. It lives outside #view, so a poll redrawing the list
// never wipes what someone is typing.
const dialog = $('app-dialog')
const form = $('app-form')
const removeBtn = form.querySelector('[data-action="remove"]')
const iconFile = form.querySelector('[data-action="icon-file"]')
const iconAuto = form.querySelector('[data-action="icon-auto"]')
let editing = null // the app being edited, or null when adding
let iconChange = null // what iconRequest() takes; null leaves the icon alone

function openDialog(app) {
  editing = app || null
  iconChange = null
  form.reset()
  form.elements.url.value = app?.url || ''
  form.elements.name.value = app?.name || ''
  $('app-dialog-title').textContent = app ? 'Edit app' : 'Add an app'
  $('app-submit').textContent = app ? 'Save' : 'Add'
  removeBtn.hidden = !app
  removeBtn.textContent = 'Remove'
  removeBtn.dataset.armed = ''
  showError('')
  drawIcon()
  dialog.showModal()
  form.elements.url.focus()
}

// drawIcon shows the icon the app will have once saved, as far as the page
// can know it: an address's picture is fetched by the server, not here.
function drawIcon() {
  const name = form.elements.name.value.trim() || editing?.name || '?'
  let icon = ''
  let hint = ''
  switch (iconChange?.kind) {
    case 'image':
      icon = iconChange.dataURL
      break
    case 'url':
      hint = 'HomeApps fetches this picture when you save.'
      break
    case 'auto':
      if (editing?.custom_icon) hint = "The app's own icon, if it has one, shows after saving."
      else icon = editing?.icon || ''
      break
    default:
      icon = editing?.icon || ''
      if (!editing) hint = "Found on the app's page if left alone."
  }
  $('app-icon-preview').innerHTML = iconHTML({ name, icon, color: editing?.color }, true)
  $('app-icon-hint').textContent = hint
  iconAuto.hidden = !(editing?.custom_icon || iconChange?.kind === 'image' || iconChange?.kind === 'url')
}

function showError(msg) {
  $('app-error').hidden = !msg
  $('app-error').textContent = msg
}

// run does one change with the dialog's buttons disabled, then closes the
// dialog and redraws; on failure the dialog stays open with the server's words.
async function run(change) {
  for (const b of form.querySelectorAll('button')) b.disabled = true
  try {
    await change()
    dialog.close()
    await refresh()
    setTimeout(refresh, SOON_MS)
  } catch (err) {
    showError(describe(err))
  } finally {
    for (const b of form.querySelectorAll('button')) b.disabled = false
  }
}

const json = (method, body) => ({ method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })

form.addEventListener('submit', (e) => {
  e.preventDefault()
  const url = normalizeAddress(form.elements.url.value)
  if (!url) {
    showError('Type the address the app opens at.')
    return
  }
  const draft = { name: form.elements.name.value, url }
  run(async () => {
    const app = editing
      ? await api(`/api/custom-apps/${encodeURIComponent(editing.id)}`, json('PUT', draft))
      : await api('/api/custom-apps', json('POST', draft))
    // From here the app exists: if the icon fails, a retry edits it rather
    // than adding it twice.
    editing = app
    $('app-dialog-title').textContent = 'Edit app'
    $('app-submit').textContent = 'Save'
    removeBtn.hidden = false
    const req = iconRequest(iconChange)
    if (req) {
      const path = `/api/custom-apps/${encodeURIComponent(app.id)}/icon`
      await api(path, req.body ? json(req.method, req.body) : { method: req.method })
    }
  })
})

form.elements.name.addEventListener('input', drawIcon)

form.elements.icon_url.addEventListener('input', () => {
  const url = normalizeAddress(form.elements.icon_url.value)
  if (url) iconChange = { kind: 'url', url }
  else if (iconChange?.kind === 'url') iconChange = null
  iconFile.value = ''
  drawIcon()
})

iconFile.addEventListener('change', async () => {
  const file = iconFile.files?.[0]
  if (!file) return
  try {
    iconChange = { kind: 'image', dataURL: await shrink(file) }
    form.elements.icon_url.value = ''
    showError('')
  } catch (err) {
    showError(describe(err))
  }
  drawIcon()
})

iconAuto.addEventListener('click', () => {
  iconChange = editing?.custom_icon ? { kind: 'auto' } : null
  form.elements.icon_url.value = ''
  iconFile.value = ''
  drawIcon()
})

// shrink reads a picked picture and redraws it as an ICON_PX square PNG, the
// whole picture centred: a few KiB to send instead of a phone photo's MiB.
// It goes through a data: URL because the page's CSP allows those, not blob:.
function shrink(file) {
  return new Promise((resolve, reject) => {
    const unusable = () => reject(new Error("That file isn't a picture HomeApps can use."))
    const reader = new FileReader()
    reader.onerror = unusable
    reader.onload = () => {
      const img = new Image()
      img.onerror = unusable
      img.onload = () => {
        const w = img.naturalWidth || ICON_PX
        const h = img.naturalHeight || ICON_PX
        const scale = ICON_PX / Math.max(w, h)
        const canvas = document.createElement('canvas')
        canvas.width = canvas.height = ICON_PX
        canvas.getContext('2d').drawImage(img, (ICON_PX - w * scale) / 2, (ICON_PX - h * scale) / 2, w * scale, h * scale)
        resolve(canvas.toDataURL('image/png'))
      }
      img.src = reader.result
    }
    reader.readAsDataURL(file)
  })
}

// Remove asks twice, in place: a WebView without a chrome client has no confirm().
removeBtn.addEventListener('click', () => {
  if (!editing) return
  if (!removeBtn.dataset.armed) {
    removeBtn.dataset.armed = '1'
    removeBtn.textContent = 'Remove for everyone?'
    return
  }
  const id = editing.id
  run(() => api(`/api/custom-apps/${encodeURIComponent(id)}`, { method: 'DELETE' }))
})

form.querySelector('[data-action="cancel"]').addEventListener('click', () => dialog.close())

// The discover dialog: scan a host, show what answered, add what is ticked.
// A scan tries every port, so it can take a minute on a host that drops
// packets; closing the dialog stops it.
const discoverDialog = $('discover-dialog')
const discoverForm = $('discover-form')
const discoverResults = $('discover-results')
const discoverAdd = $('discover-add')
const discoverScan = $('discover-scan')
let found = null // the last scan's answer, which the checkboxes index into
let scan = null // the AbortController of the scan in flight

function discoverError(msg) {
  $('discover-error').hidden = !msg
  $('discover-error').textContent = msg
}

function drawDiscover() {
  discoverResults.innerHTML = found ? discoverHTML(found) : ''
  const n = discoverPicks(found, checkedPicks()).length
  discoverAdd.hidden = !found || !found.apps.some((a) => !a.added)
  discoverAdd.disabled = n === 0
  discoverAdd.textContent = n === 0 ? 'Add' : `Add ${n}`
}

function checkedPicks() {
  return [...discoverResults.querySelectorAll('input[name="pick"]:checked')].map((el) => el.value)
}

function openDiscover(host) {
  found = null
  discoverForm.elements.host.value = host || SELF_HOST
  discoverError('')
  drawDiscover()
  discoverDialog.showModal()
  if (host) startScan()
  else discoverForm.elements.host.select()
}

async function startScan() {
  const host = discoverForm.elements.host.value.trim()
  if (!host) {
    discoverError('Type the name or address of a host on your network.')
    return
  }
  scan?.abort()
  const mine = (scan = new AbortController())
  found = null
  discoverError('')
  drawDiscover()
  discoverResults.innerHTML = '<p class="pick__note pick__note--busy">Scanning every port. This can take a minute…</p>'
  discoverScan.disabled = true
  try {
    found = await api('/api/discover', { ...json('POST', { host }), signal: mine.signal })
    drawDiscover()
  } catch (err) {
    if (mine.signal.aborted) return // closed, or a newer scan took over
    discoverResults.innerHTML = ''
    discoverError(describe(err))
  } finally {
    if (scan === mine) {
      scan = null
      discoverScan.disabled = false
    }
  }
}

discoverForm.addEventListener('submit', (e) => {
  e.preventDefault()
  startScan()
})

discoverResults.addEventListener('change', () => {
  const n = discoverPicks(found, checkedPicks()).length
  discoverAdd.disabled = n === 0
  discoverAdd.textContent = n === 0 ? 'Add' : `Add ${n}`
})

// Adds the ticked apps one at a time. One already there (someone else added
// it meanwhile) is not a failure; anything else is reported and the rest
// still go in.
discoverAdd.addEventListener('click', async () => {
  const picks = discoverPicks(found, checkedPicks())
  if (picks.length === 0) return
  for (const b of discoverForm.querySelectorAll('button')) b.disabled = true
  const failed = []
  for (const draft of picks) {
    try {
      const res = await fetch('/api/custom-apps', json('POST', draft))
      if (!res.ok && res.status !== 409) failed.push(`${draft.name}: ${(await res.json().catch(() => ({}))).error || res.status}`)
    } catch (err) {
      failed.push(`${draft.name}: ${describe(err)}`)
    }
  }
  for (const b of discoverForm.querySelectorAll('button')) b.disabled = false
  await refresh()
  setTimeout(refresh, SOON_MS)
  if (failed.length === 0) {
    discoverDialog.close()
    return
  }
  // Leave the dialog open on what went wrong, with the added ones marked.
  const added = new Set((state.apps || []).map((a) => a.url))
  for (const a of found.apps) a.added = a.added || added.has(a.url)
  drawDiscover()
  discoverError(`Could not add ${failed.join('; ')}`)
})

discoverDialog.addEventListener('close', () => scan?.abort())
discoverForm.querySelector('[data-action="cancel"]').addEventListener('click', () => discoverDialog.close())

// The developer badge: the mark in the header, thrown up full screen for
// three seconds when tapped. A tap or Escape dismisses it early.
function flashDevBadge() {
  if (document.querySelector('.dev-flash')) return
  const veil = document.createElement('div')
  veil.className = 'dev-flash'
  veil.setAttribute('role', 'presentation')
  veil.innerHTML = '<div class="dev-flash__lockup"><img class="dev-flash__logo" src="/dev-badge-full.png" alt="Built by CM Hegday — 0x434d"><span class="dev-flash__handle">github.com/chinmay28</span></div>'
  const onKey = (e) => {
    if (e.key === 'Escape') dismiss()
  }
  const timer = setTimeout(dismiss, DEV_FLASH_MS)
  function dismiss() {
    clearTimeout(timer)
    window.removeEventListener('keydown', onKey)
    veil.remove()
  }
  veil.addEventListener('click', dismiss)
  window.addEventListener('keydown', onKey)
  document.body.append(veil)
}
$('dev-badge').addEventListener('click', flashDevBadge)

view.addEventListener('click', (e) => {
  if (e.target.closest('[data-action="change-server"]')) {
    e.preventDefault()
    window.HomeAppsNative?.changeServer?.()
    return
  }
  if (e.target.closest('[data-action="toggle-edit"]')) {
    state.editingApps = !state.editingApps
    render()
    return
  }
  if (e.target.closest('[data-action="add-app"]')) {
    openDialog(null)
    return
  }
  const discover = e.target.closest('[data-action="discover"]')
  if (discover) {
    openDiscover(discover.dataset.host || '')
    return
  }
  const edit = e.target.closest('[data-action="edit-app"]')
  if (edit) {
    const app = (state.apps || []).find((a) => a.id === edit.dataset.id)
    if (app) openDialog(app)
    return
  }
  const link = e.target.closest('a[data-app]')
  if (link && !e.metaKey && !e.ctrlKey && !e.shiftKey && openApp(link.dataset.app)) e.preventDefault()
})

search.addEventListener('input', render)
search.addEventListener('keydown', (e) => {
  if (e.key !== 'Enter') return
  const first = view.querySelector('a[data-app]')
  if (first) first.click()
})

window.addEventListener('hashchange', () => {
  render()
  view.scrollTop = 0
})

// Poll while visible; refresh at once when the launcher comes back to the
// front, which is exactly when someone is about to look at it.
let timer = 0
function schedule() {
  clearInterval(timer)
  if (document.visibilityState === 'visible') timer = setInterval(refresh, POLL_MS)
}
document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'visible') refresh()
  schedule()
})

if ('serviceWorker' in navigator && window.isSecureContext && !window.HomeAppsNative) {
  navigator.serviceWorker.register('/sw.js').catch(() => {})
}

render()
loadVersion().then(render)
refresh()
schedule()
