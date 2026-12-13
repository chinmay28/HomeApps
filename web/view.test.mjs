// Tests for the web client's pure view logic: `node --test web/`.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { appsHTML, discoverHTML, discoverPicks, esc, filter, groupByHost, hostOf, hostsHTML, hue, iconHTML, iconRequest, monogram, normalizeAddress, portOf, summary } from '../server/internal/web/assets/view.js'

// /api/custom-apps' list: by name, as the server sends it.
const apps = [
  { id: 'ca-1', name: 'CountRoster', url: 'http://nakedpi.local:8787/', icon: '/api/icons/ab', color: '#5eead4', custom_icon: false, health: 'up' },
  { id: 'ca-4', name: 'NAS', url: 'https://nas.local/', icon: '', color: '', custom_icon: false, health: 'unknown' },
  { id: 'ca-3', name: 'SAND Vault', url: 'http://pi5.local:8123/', icon: '', color: '', custom_icon: false, health: 'down' },
  { id: 'ca-2', name: 'Thought Mesh', url: 'http://nakedpi.local:8881/', icon: '', color: '', custom_icon: false, health: 'up' },
]

test('monogram', () => {
  assert.equal(monogram('Thought Mesh'), 'TM')
  assert.equal(monogram('CountRoster'), 'CR')
  assert.equal(monogram('HostMan'), 'HM')
  assert.equal(monogram('BIP39 Explorer'), 'BE')
  assert.equal(monogram('tickers'), 'Ti')
  assert.equal(monogram(''), '?')
})

test('hue is stable and in range', () => {
  assert.equal(hue('SAND Vault'), hue('SAND Vault'))
  assert.ok(hue('x') >= 0 && hue('x') < 360)
})

test('hostOf and portOf read an address', () => {
  assert.equal(hostOf('http://Pi5.local:8123/x'), 'pi5.local')
  assert.equal(hostOf('http://[fd00::1]:8080/'), 'fd00::1')
  assert.equal(hostOf('not an address'), '')
  assert.equal(portOf('http://pi5.local:8123/'), 8123)
  assert.equal(portOf('http://pi5.local/'), 80)
  assert.equal(portOf('https://nas.local/'), 443)
  assert.equal(portOf('nope'), 0)
})

test('apps group by the host in their address, the launcher\'s own host first', () => {
  const names = (gs) => gs.map((g) => `${g.name}:${g.apps.map((a) => a.id).join(',')}`)
  assert.deepEqual(names(groupByHost(apps)), ['nakedpi.local:ca-1,ca-2', 'nas.local:ca-4', 'pi5.local:ca-3'])
  assert.deepEqual(names(groupByHost(apps, 'pi5.local')), ['pi5.local:ca-3', 'nakedpi.local:ca-1,ca-2', 'nas.local:ca-4'])
  assert.deepEqual(names(groupByHost(apps, 'elsewhere')), names(groupByHost(apps)))
  assert.deepEqual(groupByHost([]), [])
  assert.deepEqual(groupByHost(null), [])
  assert.equal(groupByHost([{ id: 'x', name: 'x', url: 'javascript:1' }])[0].name, 'other')
})

test('summary counts apps and hosts and says what is wrong', () => {
  assert.deepEqual(summary(apps), { text: '4 apps on 3 hosts · SAND Vault not responding', health: 'down' })
  const two = apps.map((a) => ({ ...a, health: a.health === 'unknown' ? 'down' : a.health }))
  assert.deepEqual(summary(two), { text: '4 apps on 3 hosts · 2 not responding', health: 'down' })
  assert.deepEqual(summary(apps.slice(0, 1)), { text: '1 app on 1 host · all healthy', health: 'up' })
  assert.deepEqual(summary(apps.slice(0, 2)), { text: '2 apps on 2 hosts', health: 'unknown' }, 'one unchecked app: no claim either way')
  assert.deepEqual(summary([]), { text: 'No apps yet', health: 'unknown' })
  assert.deepEqual(summary(null), { text: 'No apps yet', health: 'unknown' })
})

test('apps group by the host in their address, the launcher\'s own host first', () => {
  const names = (gs) => gs.map((g) => `${g.name}:${g.apps.map((a) => a.id).join(',')}`)
  assert.deepEqual(names(groupByHost(apps)), ['nakedpi.local:ca-1,ca-2', 'nas.local:ca-4', 'pi5.local:ca-3'])
  assert.deepEqual(names(groupByHost(apps, 'pi5.local')), ['pi5.local:ca-3', 'nakedpi.local:ca-1,ca-2', 'nas.local:ca-4'])
  assert.deepEqual(names(groupByHost(apps, 'elsewhere')), names(groupByHost(apps)))
  assert.deepEqual(groupByHost([]), [])
  assert.deepEqual(groupByHost(null), [])
  assert.equal(groupByHost([{ id: 'x', name: 'x', url: 'javascript:1' }])[0].name, 'other')
})

test('summary counts apps and hosts and says what is wrong', () => {
  assert.deepEqual(summary(apps), { text: '4 apps on 3 hosts · SAND Vault not responding', health: 'down' })
  const two = apps.map((a) => ({ ...a, health: a.health === 'unknown' ? 'down' : a.health }))
  assert.deepEqual(summary(two), { text: '4 apps on 3 hosts · 2 not responding', health: 'down' })
  assert.deepEqual(summary(apps.slice(0, 1)), { text: '1 app on 1 host · all healthy', health: 'up' })
  assert.deepEqual(summary(apps.slice(0, 2)), { text: '2 apps on 2 hosts', health: 'unknown' }, 'one unchecked app: no claim either way')
  assert.deepEqual(summary([]), { text: 'No apps yet', health: 'unknown' })
  assert.deepEqual(summary(null), { text: 'No apps yet', health: 'unknown' })
})

test('health: a dot on every tile, a count per host, the reason in words', () => {
  const html = appsHTML(apps, '')
  assert.match(html, /aria-label="CountRoster, healthy">.*?<span class="dot dot--up">/s)
  assert.match(html, /aria-label="SAND Vault, not responding">/)
  assert.match(html, />SV<span class="dot dot--down">/)
  assert.match(html, /aria-label="NAS, not checked yet">/)
  assert.match(html, /<h2>nakedpi\.local <span class="section__count section__count--ok">2 of 2 healthy</)
  assert.match(html, /<h2>pi5\.local <span class="section__count section__count--bad">0 of 1 healthy</)
  assert.match(html, /<h2>nas\.local <span class="section__count">0 of 1 healthy</, 'unchecked is neither good nor bad')
  const hosts = hostsHTML(apps, 'v1')
  assert.match(hosts, /class="row__sub row__sub--down">Not responding · http:\/\/pi5\.local:8123\//)
  assert.match(hosts, /:8123<\/span><span class="dot dot--down">/)
  assert.match(hosts, /:8787<\/span><span class="dot dot--up">/)
  // A state the client doesn't know never becomes a class name.
  assert.match(appsHTML([{ id: 'x', name: 'X', url: 'http://x/', health: '"><b>' }], ''), /dot dot--unknown/)
  // Things without a health have no dot: a scan's finds, the dialog's preview.
  assert.doesNotMatch(discoverHTML(scan), /dot--/)
  assert.doesNotMatch(iconHTML({ name: 'NAS', icon: '' }, true), /dot--/)
})

test('filter matches every word against app and host name', () => {
  const names = (list) => list.map((a) => a.name)
  assert.deepEqual(names(filter(apps, 'pi5 va')), ['SAND Vault'])
  assert.deepEqual(names(filter(apps, 'MESH')), ['Thought Mesh'])
  assert.deepEqual(names(filter(apps, 'nakedpi')), ['CountRoster', 'Thought Mesh'])
  assert.equal(filter(apps, '').length, 4)
  assert.equal(filter(apps, 'nothing').length, 0)
})

test('apps view: a section per host, real icon when known, monogram otherwise', () => {
  const html = appsHTML(apps, '', false, 'pi5.local')
  assert.ok(html.indexOf('<h2>pi5.local ') < html.indexOf('<h2>nakedpi.local '), 'the launcher\'s own host leads')
  assert.match(html, /<img src="\/api\/icons\/ab"/)
  assert.match(html, /--tile-bg:#5eead4/)
  assert.match(html, /aria-hidden="true">TM<span class="dot/)
  assert.match(html, /href="http:\/\/pi5\.local:8123\/" data-app="ca-3"/)
  assert.equal(html.match(/data-action="toggle-edit"/g).length, 1, 'one Edit for the whole grid')
  assert.match(appsHTML(apps, 'zzz'), /Nothing matches “zzz”/)
  assert.doesNotMatch(appsHTML(apps, 'mesh'), /pi5\.local|class="about"/, 'no empty sections or footer while searching')
})

test('both ways to add an app are always offered', () => {
  const empty = appsHTML([], '', false, 'pi5.local')
  assert.match(empty, /data-action="discover" data-host="pi5\.local">Discover the apps on pi5\.local</, 'one tap scans the host the launcher is on')
  assert.match(empty, /<button type="button" class="link" data-action="add-app">add any web address<\/button>/)
  assert.match(appsHTML([], ''), /data-action="discover">Discover the apps on a host</)
  const full = appsHTML(apps, '')
  assert.match(full, /data-action="add-app">Add</)
  assert.match(full, /data-action="discover">Discover</, 'no host: the dialog asks which')
})

test('everything is escaped', () => {
  const evil = [{ id: '"><x', name: '<img src=x onerror=alert(1)>', url: 'http://a/"onmouseover="x', icon: '', color: 'red;background:url(x)' },
    { id: 'i', name: 'i', url: 'http://<b>h</b>/', icon: '/x', color: 'red;background:url(x)' }]
  for (const html of [appsHTML(evil, ''), appsHTML(evil, '', true), hostsHTML(evil, 'v1'), discoverHTML({ host: '<b>h</b>', open_ports: 1, apps: evil })]) {
    assert.doesNotMatch(html, /<img src=x|<b>h<\/b>|"><x|"onmouseover/)
    assert.doesNotMatch(html, /red;background/, 'a non-hex colour never reaches a style attribute')
  }
  assert.doesNotMatch(appsHTML([], '', false, '"><script>'), /<script>/)
  assert.doesNotMatch(discoverHTML({ host: '<script>', open_ports: 0, apps: [] }), /<script>/)
  assert.equal(esc(`<&"'>`), '&lt;&amp;&quot;&#39;&gt;')
})

test('hosts view: a card per host with ports, Edit and a scan button', () => {
  const html = hostsHTML(apps, 'v2026.10.3', false, 'pi5.local')
  assert.ok(html.indexOf('<h2>pi5.local</h2>') < html.indexOf('<h2>nakedpi.local</h2>'))
  assert.match(html, /2 apps · <span class="section__count section__count--ok">2 of 2 healthy/)
  assert.match(html, /class="row__port">:8123</)
  assert.match(html, /class="row__port">:443</, 'the port a browser would use when the address names none')
  assert.match(html, /data-action="edit-app" data-id="ca-2"/)
  assert.match(html, /data-action="discover" data-host="nakedpi\.local">Discover</)
  assert.match(html, /HomeApps v2026\.10\.3/)
  assert.match(html, /data-action="discover">Discover apps on another host</)
  assert.match(hostsHTML([], 'v1'), /No hosts yet/)
})

test('the change-server link only appears inside the shell', () => {
  assert.doesNotMatch(hostsHTML(apps, 'v1'), /change-server/)
  assert.match(hostsHTML(apps, 'v1', true), /data-action="change-server"/)
})

test('edit mode: a tap edits instead of opening', () => {
  const normal = appsHTML(apps, '')
  assert.match(normal, /data-action="toggle-edit" aria-pressed="false">Edit</)
  assert.match(normal, /data-app="ca-1"/)
  const editing = appsHTML(apps, '', true)
  assert.match(editing, /data-action="toggle-edit" aria-pressed="true">Done</)
  assert.match(editing, /<button type="button" class="tile tile--edit" data-action="edit-app" data-id="ca-1"/)
  assert.match(editing, /aria-label="Edit SAND Vault"/)
  assert.doesNotMatch(editing, /data-app="ca-/, 'no tile opens its app while editing')
  assert.doesNotMatch(editing.slice(0, editing.indexOf('class="about"')), /data-action="add-app"|data-action="discover"/, 'Add and Discover step aside while editing')
})

const scan = {
  host: 'pi5.local',
  open_ports: 6,
  apps: [
    { name: 'SAND Vault', url: 'http://pi5.local:8123/', port: 8123, added: true },
    { name: 'Thought Mesh', url: 'http://pi5.local:8881/', port: 8881, added: false },
    { name: 'pi5.local:9000', url: 'https://pi5.local:9000/', port: 9000, added: false },
  ],
}

test('discover: new apps are ticked, ones already added are shown but not offered', () => {
  const html = discoverHTML(scan)
  assert.match(html, /Found 2 new apps on pi5\.local/)
  assert.match(html, /<input type="checkbox" name="pick" value="0" disabled>/)
  assert.match(html, /<input type="checkbox" name="pick" value="1" checked>/)
  assert.match(html, /<input type="checkbox" name="pick" value="2" checked>/)
  assert.equal(html.match(/pick__chip/g).length, 1)
  assert.match(html, /https:\/\/pi5\.local:9000\//)
})

test('discover: says why there is nothing to pick', () => {
  assert.match(discoverHTML({ host: 'nas.local', open_ports: 0, apps: [] }), /Nothing is listening on nas\.local/)
  assert.match(discoverHTML({ host: 'nas.local', open_ports: 3, apps: [] }), /3 open ports on nas\.local, but none of them serves a page/)
  const all = discoverHTML({ host: 'pi5.local', open_ports: 1, apps: [scan.apps[0]] })
  assert.match(all, /Every app found on pi5\.local is already here/)
  assert.doesNotMatch(all, /checked/)
  assert.match(discoverHTML(null), /that host/)
})

test('discoverPicks: only what was ticked, never one already added', () => {
  assert.deepEqual(discoverPicks(scan, ['1', '2']), [
    { name: 'Thought Mesh', url: 'http://pi5.local:8881/' },
    { name: 'pi5.local:9000', url: 'https://pi5.local:9000/' },
  ])
  assert.deepEqual(discoverPicks(scan, ['2']), [{ name: 'pi5.local:9000', url: 'https://pi5.local:9000/' }])
  assert.deepEqual(discoverPicks(scan, ['0', '1', '1', '7', 'x']), [{ name: 'Thought Mesh', url: 'http://pi5.local:8881/' }], 'added, repeated and unknown rows are dropped')
  assert.deepEqual(discoverPicks(scan, []), [])
  assert.deepEqual(discoverPicks(null, ['0']), [])
})

test('normalizeAddress reads a bare host the way an address bar does', () => {
  assert.equal(normalizeAddress('pi5.local:8080'), 'http://pi5.local:8080')
  assert.equal(normalizeAddress('  192.168.1.1  '), 'http://192.168.1.1')
  assert.equal(normalizeAddress('//nas.local'), 'http://nas.local')
  assert.equal(normalizeAddress('https://nas.local'), 'https://nas.local')
  assert.equal(normalizeAddress('HTTP://x'), 'HTTP://x')
  assert.equal(normalizeAddress('ftp://x'), 'ftp://x', 'a scheme is left for the server to refuse')
  assert.equal(normalizeAddress('javascript:alert(1)'), 'javascript:alert(1)')
  assert.equal(normalizeAddress('localhost:3000/x'), 'http://localhost:3000/x')
  assert.equal(normalizeAddress('   '), '')
})

test('iconHTML draws the dialog preview: a picture or the monogram', () => {
  assert.match(iconHTML({ name: 'NAS', icon: 'data:image/png;base64,AAAA' }, true), /<img src="data:image\/png;base64,AAAA"/)
  assert.match(iconHTML({ name: 'Thought Mesh', icon: '' }, true), /icon--sm[^>]*>TM</)
})

test('iconRequest turns the dialog\'s icon choice into a request', () => {
  assert.equal(iconRequest(null), null)
  assert.deepEqual(iconRequest({ kind: 'auto' }), { method: 'DELETE' })
  assert.deepEqual(iconRequest({ kind: 'url', url: 'https://cdn/x.png' }), { method: 'PUT', body: { url: 'https://cdn/x.png' } })
  assert.deepEqual(iconRequest({ kind: 'image', dataURL: 'data:image/png;base64,iVBO+/=' }), { method: 'PUT', body: { data: 'iVBO+/=', type: 'image/png' } })
  assert.deepEqual(iconRequest({ kind: 'image', dataURL: 'data:;base64,AAAA' }), { method: 'PUT', body: { data: 'AAAA' } })
  assert.equal(iconRequest({ kind: 'image', dataURL: 'data:text/plain,hello' }), null, 'only base64 data URLs')
  assert.equal(iconRequest({ kind: 'nope' }), null)
})
