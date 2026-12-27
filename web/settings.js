import { app, h, api, q, attempt, ask, toast, cap, size, count, scope, savePrefs, address, mapLink, findCameras, icon, pad, hm, full, brief } from './util.js'
import { KINDS } from './kinds.js'
import { row, toggle, drawControls } from './controls.js'
import { searchSetup } from './clips.js'
import { storageBar } from './library.js'
import { ordered } from './wall.js'

export const THEMES = [['dark', 'Dark'], ['light', 'Light'], ['auto', 'Same as Windows']]
export function setTheme(t) { localStorage.setItem('theme', t); document.documentElement.dataset.theme = t }
export const KEYS = [
  ['Ctrl K', 'Find anything, run any command'], ['1 to 9', 'Switch between pages'], ['?', 'Show the shortcuts'],
  ['Space', 'Play or pause'], ['← →', 'Five seconds back or on'], [', .', 'One frame back or on'], ['P N', 'Previous or next clip'],
  ['S', 'Star the clip'], ['I O', 'Mark the start and the end of a part to save'], ['F', 'Full screen'], ['M', 'Sound on or off'], ['+ −', 'Faster or slower'], ['Wheel', 'Zoom in the picture, then drag to move'],
  ['Shift click', 'Select a range of clips'],
]
export const keyTable = () => h('dl', { className: 'keys' }, KEYS.filter(([k]) => full() || k !== 'I O').map(([k, t]) => [h('dt', {}, k.split(k.includes(' to ') || k === 'Shift click' ? '\0' : ' ').map(x => h('kbd', {}, x))), h('dd', {}, t)]))

let at = ''
export const openSettings = id => { at = id; app.go('setup') }

export function settingsView(main) {
  const s = scope(), p = () => app.state.prefs
  const save = attempt(async change => { await savePrefs(change); toast('Saved') })
  // A switch goes back when the change was refused.
  const pref = (key, label) => toggle(p()[key], async (on, box) => { try { await savePrefs({ [key]: on }); toast('Saved') } catch (e) { box.checked = !on; toast(cap(e.message)) } }, label)
  const sections = []
  const section = (id, name, lead, ...kids) => { const el = h('section', { id: 'set-' + id }, h('h2', {}, name), lead && h('p', { className: 'dim' }, lead), kids); sections.push([id, name, el]); return el }
  const group = (...kids) => h('div', { className: 'panel group' }, kids)

  /* alerts */
  const kinds = new Set(p().kinds || []), muted = new Set(p().muted || [])
  const flip = (set, key, k) => on => { on ? set.add(k) : set.delete(k); save({ [key]: [...set] }) }
  const minutes = v => { const [a, b] = v.split(':').map(Number); return a * 60 + b }
  const time = (key, label) => h('input', { type: 'time', required: true, value: `${pad(p()[key] / 60 | 0)}:${pad(p()[key] % 60)}`, ariaLabel: label, onchange: e => { if (e.target.value) save({ [key]: minutes(e.target.value) }) } })
  const snooze = h('div', { className: 'opt' })
  const drawSnooze = () => {
    const on = p().snooze > Date.now() / 1000
    snooze.replaceChildren(h('div', { className: 'what' }, 'Pause for now', h('small', {}, on ? `No detection alerts until ${snoozeEnd(p().snooze)}.` : 'For when you are in the garden yourself.')),
      h('div', { className: 'set' }, on ? h('button', { onclick: () => save({ snooze: 0 }) }, 'Resume alerts') : SNOOZES().map(([t, end]) => h('button', { onclick: () => save({ snooze: end }) }, t))))
  }
  drawSnooze()
  const low = h('select', { ariaLabel: 'Low battery level', onchange: e => save({ lowBattery: +e.target.value }) },
    [...new Set([10, 15, 20, 30, 40, 50, p().lowBattery])].sort((a, b) => a - b).map(n => h('option', { value: n, selected: n === p().lowBattery }, n + '%')))
  section('alerts', 'Alerts', 'Windows notifications, also while the window is closed. Turn on “Start with Windows” to get them after a restart.', group(
    row('Detections', 'The app asks Xiaomi’s log every 20 seconds, which does not wake the cameras.', pref('notify', 'Alert me about detections')),
    row('What', '', KINDS.map(([k, , many]) => h('label', { className: 'check' }, toggle(kinds.has(k), flip(kinds, 'kinds', k), many), many))),
    app.state.cameras.length > 1 && row('Which cameras', '', ordered().map(c => h('label', { className: 'check' }, toggle(!muted.has(c.did), on => flip(muted, 'muted', c.did)(!on), c.name), c.name))),
    full() && row('When', 'Unusual: the camera saw the same thing around that hour on at most one of the last 28 days.', h('select', { ariaLabel: 'When to alert', onchange: e => save({ unusualOnly: e.target.value === '1' }) },
      h('option', { value: '0', selected: !p().unusualOnly }, 'At any hour'), h('option', { value: '1', selected: !!p().unusualOnly }, 'Only at unusual hours'))),
    row('Quiet hours', 'No detection alerts between these times, every day.', time('quietFrom', 'Quiet from'), 'to', time('quietTo', 'Quiet until'), pref('quiet', 'Quiet hours')),
    snooze,
    row('Camera problems', 'Offline for 10 minutes, low battery, memory card trouble, or three days with much less sun than usual. Quiet hours do not hold these back.', pref('health', 'Alert me about camera problems')),
    row('Low battery means', '', low),
    row('Try it', '', h('button', { onclick: attempt(() => api('testalert', {})) }, 'Send a test alert'))))

  /* copies and space */
  const usage = h('div', { className: 'opt' }, h('span', { className: 'dim' }, 'Measuring…'))
  const measure = () => api('storage').then(v => { usage.replaceChildren(storageBar(v)) }).catch(e => { usage.textContent = cap(e.message) })
  measure()
  const folder = h('input', { type: 'text', value: p().library, ariaLabel: 'Folder' })
  const keep = h('select', { ariaLabel: 'Keep copied clips for', onchange: attempt(async () => {
    const n = +keep.value, old = p().keepDays || 0
    if (n && (!old || n < old) && !await ask(`Copied clips older than ${count(n, 'day')} will be deleted from this computer for good, within the hour and from then on. Starred clips, clips with a note, snapshots, films and recordings stay.`, 'Delete old copies', true)) { keep.value = old; return }
    try { await savePrefs({ keepDays: n }); toast('Saved') } catch (e) { keep.value = old; throw e }
  }) }, [...new Set([0, 7, 14, 30, 60, 90, 180, 365, p().keepDays || 0])].sort((a, b) => a - b).map(n => h('option', { value: n, selected: n === (p().keepDays || 0) }, n ? count(n, 'day') : 'Forever')))
  section('storage', 'Copies and space', '', group(
    usage,
    row('Copy new clips to this computer', 'Checks the memory cards every 3 minutes, also while the window is closed.', pref('archive', 'Copy new clips')),
    row('Keep copied clips for', 'Starred clips and clips with a note are always kept.', keep),
    row('Folder', 'For clips, recordings, films and snapshots.', folder,
      h('button', { onclick: () => save({ library: folder.value }).then(measure) }, 'Save'), h('button', { onclick: attempt(() => api('folder', {})) }, 'Open'))))

  /* search */
  const finder = h('div')
  const drawFinder = () => {
    const st = app.state.search || {}
    finder.replaceChildren(group(st.ready
      ? row('Search clips by describing them', st.total ? `${st.indexed.toLocaleString()} of ${st.total.toLocaleString()} clips are ready to search.` : '', h('button', { onclick: attempt(async () => {
        if (await ask('Remove the search and what it learned about your clips? The clips stay.', 'Remove')) await api('search', { on: false })
      }) }, 'Remove'))
      : h('div', { className: 'opt' }, searchSetup())))
  }
  drawFinder()

  /* cameras */
  for (const c of ordered()) {
    const st = c.status || {}
    const list = group(h('p', { className: 'opt dim' }, 'Reading settings…'))
    api('controls?' + q(c.did)).then(cs => { if (!s.dead) list.replaceChildren(...drawControls(c, cs)) })
      .catch(e => list.replaceChildren(h('p', { className: 'opt bad' }, cap(e.message))))
    const about = [c.place?.room, address(c), c.product, c.baseName && `on ${c.baseName}`, c.firmware && `firmware ${c.firmware}`, st.total && `${size(st.free)} free of ${size(st.total)} on the memory card`].filter(Boolean).join(', ')
    section('cam-' + c.did, c.name, about, list)
  }
  if (full()) section('search', 'Search', '', finder)

  /* this computer */
  const homes = new Map(app.state.cameras.filter(c => c.place?.homeId).map(c => [c.place.homeId, c]))
  section('general', 'This app', '', group(
    row('Colours', '', h('select', { ariaLabel: 'Colours', onchange: e => setTheme(e.target.value) }, THEMES.map(([k, t]) => h('option', { value: k, selected: document.documentElement.dataset.theme === k }, t)))),
    row('Start with Windows', 'Without a window, so copying, alerts and battery readings go on in the background.', pref('autostart', 'Start with Windows')),
    row('Keep reading the batteries', 'Every 15 minutes, also while the window is closed. Needed for the BW400 Pro history.', pref('collect', 'Keep reading the batteries')),
    [...homes].map(([id, c]) => {
      const box = h('input', { type: 'text', value: address(c), ariaLabel: 'Address' })
      return row('Address', `From Mi Home, where this home is called “${c.place.home}”. A change here stays on this computer.`, box,
        h('button', { onclick: () => {
          const all = { ...p().addresses }, text = box.value.trim()
          if (text && text !== c.place.home) all[id] = text; else delete all[id]
          if (!text) box.value = c.place.home
          save({ addresses: all })
        } }, 'Save'),
        h('button', { title: 'Opens Google Maps in the browser and sends it this address', onclick: () => { if (box.value.trim()) window.open(mapLink(box.value.trim()), '_blank', 'noopener,noreferrer') } }, 'Open map'))
    }),
    row('Camera list', 'Looks for cameras that were added, reset or renamed in Mi Home.', h('button', { onclick: attempt(findCameras) }, 'Find cameras')),
    row('Xiaomi account', 'Signing out keeps everything saved on this computer.', h('button', { onclick: attempt(async () => { if (await ask('Sign out of Xiaomi? Alerts and copying stop until you sign in again.', 'Sign out')) await api('logout', {}) }) }, 'Sign out')),
    row('Version', full() ? 'Everything, with rules, events, films, activity, the wall and clip search.' : 'Without rules, events, films, activity, the wall and clip search. Start the full version to use those: it takes over with the same settings.', h('strong', {}, full() ? 'Full' : 'Light')),
    row('Support this project', 'The app is free. If it is useful to you, you can give something on Ko‑fi.', h('button', { title: 'Opens ko-fi.com in the browser', onclick: () => window.open('https://ko-fi.com/lefkios', '_blank', 'noopener,noreferrer') }, 'Support')),
    row('Quit', full() ? 'Also stops alerts, rules and copying new clips.' : 'Also stops alerts and copying new clips.', h('button', { onclick: attempt(() => api('quit', {})) }, 'Quit'))))
  section('keys', 'Shortcuts', '', group(keyTable()))

  const nav = h('nav', { ariaLabel: 'Settings' }, sections.map(([id, name, el]) => h('button', { className: 'pick', title: name, onclick: () => { mark(id); el.scrollIntoView({ behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' }) } }, h('span', { className: 'cut' }, id.startsWith('cam-') ? brief(id.slice(4)) : name))))
  const mark = id => sections.forEach(([x], i) => nav.children[i].toggleAttribute('aria-current', x === id))
  mark(sections[0][0])
  main.replaceChildren(h('header', { className: 'head' }, h('div', {}, h('h1', {}, 'Settings'))), h('div', { className: 'setup' }, nav, h('div', { className: 'sets' }, sections.map(x => x[2]))))
  const onScroll = () => {
    const top = main.getBoundingClientRect().top + 90, end = main.scrollTop + main.clientHeight >= main.scrollHeight - 4
    mark((end ? sections.at(-1) : sections.findLast(([, , el]) => el.getBoundingClientRect().top <= top) || sections[0])[0])
  }
  main.addEventListener('scroll', onScroll, { passive: true })
  s.add(() => main.removeEventListener('scroll', onScroll))
  if (at) { const id = at; at = ''; requestAnimationFrame(() => document.getElementById('set-' + id)?.scrollIntoView()) }
  s.on('state', drawSnooze)
  s.on('search', drawFinder)
  return s.end
}

export const snoozeEnd = t => new Date(t * 1000).toDateString() === new Date().toDateString() ? hm(t) : `tomorrow, ${hm(t)}`
export function SNOOZES() {
  const now = Date.now() / 1000 | 0, morning = new Date()
  if (morning.getHours() >= 7) morning.setDate(morning.getDate() + 1)
  morning.setHours(7, 0, 0, 0)
  return [['1 hour', now + 3600], ['4 hours', now + 4 * 3600], ['Until 7:00', morning / 1000]]
}
