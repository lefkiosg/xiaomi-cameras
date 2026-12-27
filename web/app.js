import { $, h, app, api, ask, attempt, camera, on, emit, toast, cap, count, icon, iconButton, findCameras, isLow, savePrefs, keepToast, full, brief } from './util.js'
import { loadMarks } from './data.js'
import { wallView, focusOn, ordered } from './wall.js'
import { clipsView, searchFor, showClip, showEvents } from './clips.js'
import { libraryView, showFilms } from './library.js'
import { activityView } from './activity.js'
import { powerView, showCamera } from './power.js'
import { settingsView, openSettings, setTheme, THEMES, SNOOZES, snoozeEnd, keyTable } from './settings.js'
import { palette } from './palette.js'
import { view as play } from './viewer.js'
import { rulesView, newRule } from './rules.js'
import { openScreen } from './screen.js'

const main = $('#main'), rail = $('#rail')
let view = '', leave = () => {} // cleans up the current view

const ALL = [['live', 'Live'], ['clips', 'Recordings'], ['library', 'Library'], ['activity', 'Activity'], ['power', 'Battery'], ['rules', 'Rules'], ['setup', 'Settings']]
const pages = () => full() ? ALL : ALL.filter(([k]) => k !== 'activity' && k !== 'rules')
const views = { live: wallView, clips: clipsView, library: libraryView, activity: activityView, power: powerView, rules: rulesView, setup: settingsView, sign: signView }

function go(name, did) {
  if (name === 'power' && did) showCamera(did)
  leave()
  view = name
  main.className = name
  main.scrollTop = 0
  leave = views[name](main)
  if (name !== 'sign') history.replaceState(null, '', '#' + name) // a reload comes back here
  drawRail()
}
app.go = go
app.search = text => { searchFor(text); go('clips') }
const watch = did => { if (view === 'live') { emit('focus', did) } else { focusOn(did); go('live') } drawRail() }

/* ---- the rail ---- */

let railText = ''
function drawRail() {
  const { cameras, prefs, error, film } = app.state
  const saving = cameras.reduce((n, c) => n + (c.saving || 0), 0), snoozed = prefs.snooze > Date.now() / 1000
  // Redrawing only on a change keeps the focus where it is.
  const text = JSON.stringify([view, error, saving, film, snoozed && prefs.snooze, prefs.notify, ordered().map(c => [c.did, c.name, c.online, c.recording, c.status?.battery, c.status?.charging])])
  if (text === railText) return
  railText = text
  rail.replaceChildren(
    h('button', { className: 'find', title: 'Find anything (Ctrl K)', onclick: openPalette }, icon('search'), h('span', {}, 'Find'), h('kbd', {}, 'Ctrl K')),
    h('nav', { ariaLabel: 'Main' }, pages().map(([k, name]) => h('button', { title: name, 'aria-current': k === view ? 'page' : null, onclick: () => { focusOn(null); go(k) } }, icon(k), h('span', {}, name)))),
    cameras.length ? h('div', { className: 'cams', role: 'group', ariaLabel: 'Cameras' }, h('h2', {}, 'Cameras'), ordered().map(c => {
      const b = c.status?.battery
      return h('button', { title: `Show ${c.name}`, onclick: () => watch(c.did) }, h('i', { className: 'dot ' + (c.recording ? 'rec' : c.online ? 'ok' : 'off') }), h('span', { className: 'cut' }, brief(c.did)),
        h('small', { className: 'num' + (!c.online || isLow(c) ? ' low' : '') }, !c.online ? 'Offline' : c.recording ? 'Recording' : b != null ? `${b}%` : ''))
    })) : '',
    h('div', { className: 'foot' },
      error ? h('p', { className: 'low', role: 'status' }, cap(error)) : '',
      saving ? h('p', { className: 'dim', role: 'status' }, `Saving ${count(saving, 'clip')}`) : '',
      film?.busy ? h('button', { title: 'Cancel making the film', onclick: attempt(async () => { if (await ask('Stop making this film?', 'Stop')) await api('film', { cancel: true }) }) }, icon('film'), h('span', {}, film.total > 1 ? `Making a film, ${film.done} of ${film.total}` : 'Cutting the video')) : '',
      h('button', { className: snoozed ? 'low' : '', title: 'Alerts', onclick: alertMenu }, icon(prefs.notify && !snoozed ? 'bell' : 'belloff'), h('span', {}, !prefs.notify ? 'Alerts are off' : snoozed ? `Paused until ${snoozeEnd(prefs.snooze)}` : 'Alerts are on'))))
}
function alertMenu() {
  const { prefs } = app.state
  if (!prefs.notify) return openSettings('alerts')
  const snoozed = prefs.snooze > Date.now() / 1000
  const act = (label, end) => h('button', { onclick: attempt(async () => { d.close(); await savePrefs({ snooze: end }); toast(end ? `No detection alerts until ${snoozeEnd(end)}` : 'Alerts are on again') }) }, label)
  const d = h('dialog', { className: 'ask' }, h('h2', {}, snoozed ? `Alerts are paused until ${snoozeEnd(prefs.snooze)}` : 'Pause detection alerts'),
    h('div', { className: 'stack' }, snoozed ? act('Resume now', 0) : SNOOZES().map(([t, end]) => act(t, end)), h('button', { className: 'quiet', onclick: () => { d.close(); openSettings('alerts') } }, 'Alert settings')))
  d.onclick = e => { if (e.target === d) d.close() }
  d.onclose = () => { keepToast(d); d.remove() }
  document.body.append(d)
  d.showModal()
}

/* ---- commands and shortcuts ---- */

function openPalette() {
  if (rail.hidden) return
  const { cameras, prefs } = app.state, snoozed = prefs.snooze > Date.now() / 1000
  palette([
    ...pages().map(([k, name], i) => ({ icon: k, name, also: 'go to page open', key: String(i + 1), run: () => { focusOn(null); go(k) } })),
    ...ordered().map(c => ({ icon: 'live', name: `Show ${c.name}`, also: 'camera watch live ' + (c.place?.room || ''), run: () => watch(c.did) })),
    { icon: 'play', name: 'Watch all cameras live', also: 'start stream', run: () => { focusOn(null); go('live'); emit('watchall') } },
    ...ordered().map(c => ({ icon: 'record', name: `${c.recording ? 'Stop recording' : 'Record'} ${c.name}`, run: attempt(async () => { await api('record?did=' + encodeURIComponent(c.did), { on: !c.recording }); toast(c.recording ? 'Recording saved' : `Recording ${c.name}`) }) })),
    ...(!prefs.notify ? [] : snoozed ? [{ icon: 'bell', name: 'Resume alerts', run: attempt(() => savePrefs({ snooze: 0 })) }]
      : SNOOZES().map(([t, end]) => ({ icon: 'belloff', name: `Pause alerts: ${t.toLowerCase()}`, also: 'snooze mute notifications', run: attempt(async () => { await savePrefs({ snooze: end }); toast(`No detection alerts until ${snoozeEnd(end)}`) }) }))),
    ...THEMES.map(([k, t]) => ({ icon: 'setup', name: `Colours: ${t.toLowerCase()}`, also: 'theme mode appearance', run: () => setTheme(k) })),
    ...ordered().map(c => ({ icon: 'setup', name: `Settings of ${c.name}`, run: () => openSettings('cam-' + c.did) })),
    ...(cameras.length && full() ? [{ icon: 'screen', name: 'Open the wall', also: 'full screen kiosk monitor clock', run: openScreen }] : []),
    ...(cameras.length > 1 && full() ? [{ icon: 'events', name: 'Events seen by several cameras', also: 'incident together side by side', run: () => { showEvents(); go('clips') } }] : []),
    ...(!full() ? [] : [{ icon: 'rules', name: 'New rule', also: 'automation light record when', run: () => { go('rules'); newRule() } },
    { icon: 'film', name: 'Films', also: 'library export video', run: () => { showFilms(); go('library') } }]),
    { icon: 'setup', name: 'Alert settings', also: 'notifications quiet hours', run: () => openSettings('alerts') },
    { icon: 'setup', name: 'Copies and disk space', also: 'storage folder archive clean up settings', run: () => openSettings('storage') },
    { icon: 'folder', name: 'Open the folder with saved files', run: attempt(() => api('folder', {})) },
    { icon: 'refresh', name: 'Look for new cameras', also: 'find refresh', run: attempt(() => findCameras()) },
    { icon: 'setup', name: 'Shortcuts', also: 'keyboard keys help', key: '?', run: showKeys },
  ].filter(c => cameras.length || !/camera/.test(c.name)))
}
function showKeys() {
  const d = h('dialog', { className: 'ask wide' }, h('div', { className: 'row' }, h('h2', {}, 'Shortcuts'), h('span', { className: 'push' }), iconButton('close', 'Close', () => d.close())), keyTable())
  d.onclose = () => { keepToast(d); d.remove() }
  document.body.append(d)
  d.showModal()
}
document.addEventListener('keydown', e => {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); if (!document.querySelector('dialog[open]')) openPalette(); return }
  if (rail.hidden || e.ctrlKey || e.altKey || e.metaKey || document.querySelector('dialog[open]') || e.target.matches('input:not([type=checkbox],[type=range]),select,textarea')) return
  if (e.key === '?') { e.preventDefault(); showKeys() }
  const page = pages()[+e.key - 1]
  if (page) { focusOn(null); go(page[0]) }
})

/* ---- sign in ---- */

function signView() {
  const err = h('p', { className: 'bad', role: 'alert' })
  const form = h('form', { className: 'sign panel' })
  const field = (label, name, type = 'text', auto = 'off') => h('label', {}, label, h('input', { name, type, required: true, autocomplete: auto }))
  const step = (text, ...fields) => {
    form.replaceChildren(h('img', { className: 'mark', src: 'icon.svg', alt: '' }), h('h1', {}, 'Sign in to Xiaomi'), h('p', { className: 'dim' }, text), ...fields, err, h('button', { className: 'primary' }, 'Continue'))
    $('input', form)?.focus()
  }
  const first = () => step('Use the account from the Mi Home app. The password goes to Xiaomi only and is not stored.',
    field('Email, phone or Xiaomi ID', 'username', 'text', 'username'), field('Password', 'password', 'password', 'current-password'))
  form.onsubmit = async e => {
    e.preventDefault()
    const b = $('button', form)
    b.disabled = true
    err.textContent = ''
    try {
      const r = await api('login', Object.fromEntries(new FormData(form)))
      if (r.captcha) step('Type the characters in the picture.', h('img', { src: r.captcha, alt: 'Captcha' }), field('Characters', 'captcha'))
      else if (r.verify != null) step(`Xiaomi sent a code to ${r.verify || 'you'}.`, field('Code', 'code', 'text', 'one-time-code'))
      else await sync()
    } catch (x) { err.textContent = cap(x.message) }
    b.disabled = false
  }
  first()
  main.replaceChildren(form)
  return () => {}
}

/* ---- frame ---- */

async function sync() {
  app.state = await api('state')
  document.title = full() ? 'Xiaomi Cameras' : 'Xiaomi Cameras Light'
  const signed = app.state.signedIn || app.state.restoring
  rail.hidden = !signed
  if (!signed && view !== 'sign') return go('sign')
  if (signed && view === 'sign') go('live')
  drawRail()
  emit('state')
}
on('state', drawRail)
on('order', () => { railText = ''; drawRail() })
setInterval(() => { if (!rail.hidden) drawRail() }, 30000) // a pause of the alerts may be over

function listen() {
  const es = new EventSource('/api/events')
  let lost
  es.onopen = () => { clearTimeout(lost); sync().catch(() => {}) }
  es.onerror = () => { clearTimeout(lost); lost = setTimeout(() => ended(es), 8000) }
  es.onmessage = e => {
    const { type, data } = JSON.parse(e.data)
    if (type === 'quit') return ended(es)
    if (type === 'marks') { loadMarks().catch(() => {}); emit('dropped'); return }
    if (type === 'search') app.state.search = data
    if (type === 'film') {
      app.state.film = data.finished ? {} : data
      drawRail()
      if (data.finished) filmDone(data)
    }
    if (['progress', 'power', 'clips', 'detections', 'search', 'film', 'rules'].includes(type)) return emit(type, data)
    if (type === 'saving' && !data.left && data.failed) toast(`${count(data.failed, 'clip')} could not be saved. ${data.full ? 'The disk is almost full.' : 'Try again later.'}`)
    if (type === 'recording') toast(`Recording stopped. ${cap(data.error)}.`)
    if (type !== 'state') emit(type, data)
    sync().catch(() => {})
  }
}
function filmDone(d) {
  const n = d.films?.length || 0, left = d.skipped ? `. ${count(d.skipped, 'clip')} could not be used` : ''
  if (d.cancelled) toast('Stopped. No film was saved')
  else if (d.error) toast(`The film could not be made: ${d.error}`)
  else toast((n > 1 ? `${n} films saved, one for each video format` : 'Film saved') + left, { label: 'Watch', run: () => {
    document.querySelectorAll('dialog[open]').forEach(x => x.close())
    showFilms(); go('library')
    play(d.films.map(x => ({ ...x, file: true })), 0)
  } })
}
function ended(es) {
  es.close()
  leave(); leave = () => {}
  rail.hidden = true
  document.querySelectorAll('dialog[open]').forEach(d => d.close())
  main.replaceChildren(h('p', { className: 'empty' }, 'Xiaomi Cameras has stopped. Start it again to continue.'))
  window.close()
}

try {
  // A notification leads to a clip or to a camera's battery.
  const [to, did, t] = location.hash.slice(1).split('/')
  await sync()
  if (app.state.signedIn || app.state.restoring) {
    loadMarks().catch(() => {})
    if (to === 'live' && did) { focusOn(did); go('live'); emit('play', did) } else if (to === 'clips' && did) { showClip(did, +t); go('clips') } else go(pages().some(([k]) => k === to) ? to : 'live', did)
  }
  listen()
} catch (e) { main.replaceChildren(h('p', { className: 'empty' }, e.message)) }
