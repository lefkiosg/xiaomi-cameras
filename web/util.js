// Helpers and state shared by all views.
export const $ = (s, el = document) => el.querySelector(s)

// h('button', { className: 'x', onclick }, 'text', child)
export function h(tag, props = {}, ...kids) {
  const el = document.createElement(tag)
  for (const [k, v] of Object.entries(props || {})) {
    if (k in el && k !== 'list') el[k] = v
    else if (v === true) el.setAttribute(k, '')
    else if (v != null && v !== false) el.setAttribute(k === 'className' ? 'class' : k, v)
  }
  el.append(...kids.flat(3).filter(k => k != null && k !== false))
  return el
}

/* ---- icons, drawn on a 24 grid ---- */

const ICONS = {
  live: 'M3 7h11a2 2 0 0 1 2 2v6a2 2 0 0 1-2 2H3zM16 11l5-3v8l-5-3',
  clips: 'M4 5h16v14H4zM4 9h16M8 5v4M16 5v4M10.5 12v4l3.5-2z',
  library: 'M4 6h16v13H4zM4 16l5-5 4 4 2-2 5 4M15.5 9.5h.01',
  activity: 'M4 20V10M10 20V4M16 20v-7M21 20H3',
  power: 'M3 8h15v8H3zM21 11v2M11 9.5 8.5 12.5h4L10 15',
  setup: 'M4 7h9M17 7h3M4 17h3M11 17h9M15 5v4M9 15v4',
  bell: 'M6 16V11a6 6 0 0 1 12 0v5l1.5 2h-15zM10 21h4',
  belloff: 'M6 16V11a6 6 0 0 1 9-5.2M18 11v5l1.5 2H8M10 21h4M4 4l16 16',
  search: 'M10.5 4a6.5 6.5 0 1 1 0 13 6.5 6.5 0 0 1 0-13zM15.5 15.5 20 20',
  play: 'M7 5v14l12-7z', pause: 'M8 5v14M16 5v14', stop: 'M6 6h12v12H6z',
  sound: 'M4 10v4h4l5 4V6l-5 4zM16.5 9a4 4 0 0 1 0 6M19 6.5a8 8 0 0 1 0 11',
  mute: 'M4 10v4h4l5 4V6l-5 4zM17 10l4 4M21 10l-4 4',
  snap: 'M4 8h4l1.5-2.5h5L16 8h4v11H4zM12 10.5a3 3 0 1 1 0 6 3 3 0 0 1 0-6z',
  record: 'M12 6a6 6 0 1 1 0 12 6 6 0 0 1 0-12z',
  back15: 'M5 5v5h5M5.5 10A7.5 7.5 0 1 1 5 14',
  mic: 'M12 4a2.5 2.5 0 0 1 2.5 2.5v5a2.5 2.5 0 0 1-5 0v-5A2.5 2.5 0 0 1 12 4zM6 11.5a6 6 0 0 0 12 0M12 17.5V21',
  tune: 'M5 4v7M5 15v5M12 4v3M12 11v9M19 4v9M19 17v3M3 13h4M10 9h4M17 15h4',
  pip: 'M3 5h18v14H3zM12 12h6v4h-6z',
  big: 'M4 5h16v14H4zM8 9h8v6H8z', grid: 'M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z',
  full: 'M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5',
  star: 'M12 4l2.4 5.1 5.6.7-4.1 3.8 1.1 5.5L12 16.4 7 19.1l1.1-5.5L4 9.8l5.6-.7z',
  save: 'M12 4v11M7 10.5l5 5 5-5M4 20h16', bin: 'M5 7h14M9 7V4h6v3M7 7l1 13h8l1-13',
  folder: 'M3 6h6l2 2h10v11H3z', close: 'M6 6l12 12M18 6 6 18', check: 'M5 12.5l4.5 4.5L19 7.5',
  left: 'M14.5 6 8.5 12l6 6', right: 'M9.5 6l6 6-6 6', refresh: 'M19 5v5h-5M18.5 10A7.5 7.5 0 1 0 19 14',
  events: 'M3 5h8v8H3zM13 11h8v8h-8zM15 5h6M3 19h6', rules: 'M13 3 5 13.5h6L10 21l9-11h-6.5z', film: 'M4 5h16v14H4zM8 5v14M16 5v14M4 9.7h4M4 14.3h4M16 9.7h4M16 14.3h4',
  trim: 'M6 4.5a2.5 2.5 0 1 1 0 5 2.5 2.5 0 0 1 0-5zM6 14.5a2.5 2.5 0 1 1 0 5 2.5 2.5 0 0 1 0-5zM8 8.4 20 17M8 15.6 20 7', screen: 'M3 4h18v12H3zM8 20h8M12 16v4', edit: 'M4 20l1-4.5L16 4.5l3.5 3.5L8.5 19z',
  frameback: 'M17 6l-8 6 8 6zM6 6v12', framenext: 'M7 6l8 6-8 6zM18 6v12', add: 'M12 5v14M5 12h14',
}
const NS = 'http://www.w3.org/2000/svg'
export function icon(name) {
  const svg = document.createElementNS(NS, 'svg')
  svg.setAttribute('viewBox', '0 0 24 24'); svg.setAttribute('class', 'icon'); svg.setAttribute('aria-hidden', 'true')
  const p = document.createElementNS(NS, 'path')
  p.setAttribute('d', ICONS[name])
  svg.append(p)
  return svg
}
// A button that shows only an icon still says what it does.
export const iconButton = (name, label, onclick, props = {}) =>
  h('button', { type: 'button', title: label, ariaLabel: label, onclick, ...props, className: 'ib ' + (props.className || '') }, icon(name))

/* ---- server ---- */

export async function api(path, body, raw) {
  const res = await fetch('/api/' + path, body === undefined ? {} : { method: 'POST', body: raw ? body : JSON.stringify(body) })
  const text = await res.text()
  let v = {}
  try { v = JSON.parse(text) } catch { v = { error: text } }
  if (!res.ok) throw new Error(v.error || res.statusText)
  return v
}
export const q = did => 'did=' + encodeURIComponent(did)

let toastTimer
export function toast(text, action) {
  const t = $('#toast')
  t.replaceChildren(h('span', {}, text), action ? h('button', { onclick: () => { t.classList.remove('show'); action.run() } }, action.label) : '')
  // A dialog covers the rest of the page, so the message goes inside it.
  ;([...document.querySelectorAll('dialog[open]')].at(-1) || document.body).append(t)
  t.classList.add('show')
  clearTimeout(toastTimer)
  toastTimer = setTimeout(() => t.classList.remove('show'), action ? 8000 : 4500)
}
export const attempt = f => async (...a) => { try { return await f(...a) } catch (e) { toast(cap(e.message)) } }

export function ask(text, yes = 'Continue', danger = false) {
  return new Promise(done => {
    const d = h('dialog', { className: 'ask' }, h('p', {}, text), h('div', { className: 'row end' },
      h('button', { onclick: () => d.close('') }, 'Cancel'), h('button', { className: danger ? 'danger' : 'primary', onclick: () => d.close('yes') }, yes)))
    d.onclose = () => { keepToast(d); d.remove(); done(d.returnValue === 'yes') }
    document.body.append(d)
    d.showModal()
  })
}
export const keepToast = d => { const t = $('#toast', d); if (t) document.body.append(t) }

/* ---- what the views share ---- */

export const app = { state: { cameras: [], prefs: {} }, marks: {}, go: () => {} }
// The light edition leaves out what a plain viewer does not need.
export const full = () => app.state.edition !== 'light'
export const camera = did => app.state.cameras.find(c => c.did === did)
// Names from the factory are long and begin alike. Where space is tight, the
// words that all of them share are left out, unless that makes two the same.
export function brief(did) {
  const all = app.state.cameras.map(c => c.name.split(/\s+/)), name = camera(did)?.name || ''
  if (all.length < 2 || name.length <= 20) return name
  const cut = words => words.filter(w => !all.every(o => o.includes(w))).join(' ')
  const short = all.map(cut)
  return short.every(Boolean) && new Set(short).size === short.length ? cut(name.split(/\s+/)) : name
}

const subs = new Map()
export function on(type, f) {
  if (!subs.has(type)) subs.set(type, new Set())
  subs.get(type).add(f)
  return () => subs.get(type).delete(f)
}
export const emit = (type, data) => { for (const f of [...subs.get(type) || []]) f(data) }
// scope collects what a view has to undo when it is left.
export function scope() {
  const offs = []
  const s = { dead: false, on: (type, f) => { offs.push(on(type, f)) }, add: f => { offs.push(f) }, end: () => { s.dead = true; offs.forEach(f => f()) } }
  return s
}

let saving = Promise.resolve()
export const savePrefs = change => saving = saving.catch(() => {}).then(async () => {
  await api('prefs', { ...app.state.prefs, ...change })
  Object.assign(app.state.prefs, change)
  emit('state')
})

// makeFilm joins clips, or parts of them, into one video in the library.
export const partOf = (x, from = 0, to = 0) => ({ did: x.did, start: x.start || 0, kind: x.file ? x.kind : '', name: x.file ? x.name : '', from, to })
export async function makeFilm(parts) {
  await api('film', { parts })
  app.state.film = { busy: true, done: 0, total: parts.length }
  emit('film', app.state.film)
  toast(parts.length > 1 ? `Making a film of ${parts.length} clips` : 'Cutting the video')
}

export const remember = (key, v) => localStorage.setItem(key, JSON.stringify(v))
export const recall = (key, or) => { try { return JSON.parse(localStorage.getItem(key)) ?? or } catch { return or } }

/* ---- words and numbers ---- */

export const cap = s => s ? s[0].toUpperCase() + s.slice(1) : ''
export const pad = n => String(n).padStart(2, '0')
export const keyOf = d => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
export const dayOf = s => keyOf(new Date(s * 1000))
export const noon = day => new Date(day + 'T12:00')
export const midnight = day => new Date(day + 'T00:00') / 1000
export const clock = s => new Date(s * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' })
export const hm = s => new Date(s * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
export const longDay = day => noon(day).toLocaleDateString([], { weekday: 'long', day: 'numeric', month: 'long' })
export const fullDay = day => noon(day).toLocaleDateString([], { weekday: 'short', day: 'numeric', month: 'long' })
export const shortDay = day => noon(day).toLocaleDateString([], { day: 'numeric', month: 'short' })
export const nearDay = day => day === dayOf(Date.now() / 1000) ? 'Today' : day === dayOf(Date.now() / 1000 - 86400) ? 'Yesterday' : longDay(day)
export const length = s => `${Math.floor(s / 60)}:${pad(Math.floor(s % 60))}`
export const count = (n, one, many = one + 's') => `${n.toLocaleString()} ${n === 1 ? one : many}`
export const size = b => b >= 2 ** 30 ? (b / 2 ** 30).toFixed(b < 10 * 2 ** 30 ? 1 : 0) + ' GB' : b >= 2 ** 20 ? Math.round(b / 2 ** 20) + ' MB' : Math.ceil(b / 1024) + ' KB'
export function ago(s) {
  const m = Math.round((Date.now() / 1000 - s) / 60)
  if (m < 1) return 'just now'
  if (m < 60) return `${m} min ago`
  const day = dayOf(s)
  return day === dayOf(Date.now() / 1000) ? hm(s) : `${nearDay(day).startsWith('Y') ? 'Yesterday' : shortDay(day)}, ${hm(s)}`
}

export function saveCSV(name, rows) {
  const text = rows.map(r => r.map(v => /[",\n]/.test(v) ? `"${String(v).replaceAll('"', '""')}"` : v).join(',')).join('\r\n')
  const url = URL.createObjectURL(new Blob(['\ufeff' + text], { type: 'text/csv' }))
  h('a', { href: url, download: name }).click()
  setTimeout(() => URL.revokeObjectURL(url), 10000)
}

/* ---- zooming into a picture ---- */

// Wheel zooms at the pointer, dragging moves the enlarged picture.
export function zoomable(stage, el, changed = () => {}) {
  const z = { k: 1, x: 0, y: 0 }
  let moved = false
  function pan(dx, dy) {
    const mx = stage.clientWidth * (z.k - 1) / 2, my = stage.clientHeight * (z.k - 1) / 2
    z.x = Math.max(-mx, Math.min(mx, z.x + dx))
    z.y = Math.max(-my, Math.min(my, z.y + dy))
    el.style.transform = z.k > 1 ? `translate(${z.x}px,${z.y}px) scale(${z.k})` : ''
    stage.classList.toggle('zoomed', z.k > 1)
    changed()
  }
  z.set = (k, px = 0, py = 0) => {
    const old = z.k
    k = Math.max(1, Math.min(8, k))
    z.x = px - (px - z.x) * k / old // keep the point under the pointer in place
    z.y = py - (py - z.y) * k / old
    z.k = k
    pan(0, 0)
  }
  z.dragged = () => moved
  stage.addEventListener('wheel', e => {
    if (el.hidden || z.k === 1 && e.deltaY > 0) return
    e.preventDefault()
    const r = stage.getBoundingClientRect()
    z.set(z.k * (e.deltaY < 0 ? 1.25 : .8), e.clientX - r.left - r.width / 2, e.clientY - r.top - r.height / 2)
  }, { passive: false })
  stage.addEventListener('pointerdown', e => { moved = false; if (z.k > 1 && !e.target.closest('button,input,select,.quick')) stage.setPointerCapture(e.pointerId) })
  stage.addEventListener('pointermove', e => { if (stage.hasPointerCapture(e.pointerId)) { if (e.movementX || e.movementY) moved = true; pan(e.movementX, e.movementY) } })
  return z
}

export function grab(video, width) {
  if (!video.videoWidth) return null
  const k = width ? width / video.videoWidth : 1
  const cv = h('canvas', { width: video.videoWidth * k, height: video.videoHeight * k })
  cv.getContext('2d').drawImage(video, 0, 0, cv.width, cv.height)
  return cv
}
export async function snapshot(video, did) {
  const cv = grab(video)
  if (!cv) return toast('Wait for the picture first')
  const blob = await new Promise(r => cv.toBlob(r, 'image/jpeg', .94))
  await api('snapshot?' + q(did), blob, true)
  toast('Snapshot saved', { label: 'Open library', run: () => { document.querySelectorAll('dialog[open]').forEach(d => d.close()); app.go('library') } })
}

/* ---- cameras ---- */

// The home's name in Mi Home is often its address. Settings can correct it.
export const address = c => app.state.prefs.addresses?.[c.place?.homeId] || c.place?.home || ''
export const mapLink = text => 'https://www.google.com/maps/search/?api=1&query=' + encodeURIComponent(text)
export const isLow = c => c.status?.battery != null && c.status.battery <= (app.state.prefs.lowBattery || 20)

export async function findCameras(e) {
  const b = e?.currentTarget
  if (b) b.disabled = true
  toast('Looking for cameras…')
  try {
    const r = await api('refresh', {})
    toast([r.added.length && `New or changed: ${r.added.join(', ')}`, r.removed.length && `Removed: ${r.removed.join(', ')}`].filter(Boolean).join('. ')
      || (r.count ? `No change: ${count(r.count, 'camera')} found` : 'No cameras in this Xiaomi account'))
  } finally { if (b) b.disabled = false }
}
