// The wall: a spare screen with all cameras and a clock. To spare batteries,
// a camera goes live only for a while after it saw something, unless asked to.
import { app, h, scope, camera, ask, hm, ago, icon, iconButton, keepToast, emit, cap } from './util.js'
import { ordered } from './wall.js'
import { LivePlayer } from './live.js'
import { clipsOf, detectionsOf, thumb } from './data.js'
import { kindName } from './kinds.js'

const AWAKE = 60 // seconds of live picture after a detection

export function openScreen() {
  if (document.querySelector('.screenwall') || !app.state.cameras.length) return
  emit('stopall') // each camera is needed here
  const s = scope()
  let always = false, idle
  const time = h('strong', { className: 'num' }), date = h('span'), said = h('p', { className: 'said', role: 'status' })
  const mode = h('button', { onclick: async () => {
    if (!always && !await ask('Keep every camera live? Battery cameras cannot sleep then: without sun they run empty within a day or so.', 'Keep live')) return
    always = !always
    draw()
  } })
  const grid = h('div', { className: 'grid' })
  const bar = h('header', {}, time, date, said, h('span', { className: 'push' }), mode, iconButton('close', 'Close the wall (Esc)', () => d.close()))
  const d = h('dialog', { className: 'screenwall', ariaLabel: 'Wall' }, grid, bar)
  const tiles = new Map()

  function tile(c) {
    const video = h('video', { muted: true, autoplay: true, playsInline: true, hidden: true }), still = h('span', { className: 'poster' }), tag = h('span', { className: 'live-tag', hidden: true }, 'Live'), note = h('span', { className: 'dim' })
    const el = h('button', { className: 'pane', title: `Watch ${c.name} live for a minute`, onclick: () => { t.until = t.player && !t.seen ? 0 : Date.now() + AWAKE * 1000; t.seen = false; draw() } }, still, video, h('span', { className: 'who' }, h('strong', {}, c.name), tag, note))
    const t = { el, video, note, tag, player: null, until: 0, seen: false, shown: 0 }
    t.draw = () => {
      const last = clipsOf(c.did).list.filter(x => x.card || x.pc).at(-1)
      const cam = camera(c.did), want = cam?.online && (always || t.until > Date.now())
      if (want && !t.player) t.player = new LivePlayer(video, c.did, { state: p => { video.hidden = p !== 'live'; tag.hidden = p !== 'live'; t.phase = p; say() }, talk: () => {} })
      if (!want && t.player) { t.player.close(); t.player = null; t.phase = ''; t.seen = false; video.hidden = tag.hidden = true }
      if (last && last.start !== t.shown) { t.shown = last.start; still.replaceChildren(thumb(last)) }
      el.classList.toggle('alert', t.seen)
      say()
      function say() {
        const err = /^(error|failed): (.*)/.exec(t.phase || '')
        note.textContent = !cam?.online ? 'Offline' : err ? cap(err[2]) : t.player && t.phase !== 'live' ? 'Waking up…' : t.player ? '' : last ? ago(last.start) : ''
      }
    }
    return t
  }
  function draw() {
    if (s.dead) return
    for (const [did, t] of tiles) if (!camera(did)) { t.player?.close(); t.el.remove(); tiles.delete(did) }
    for (const c of ordered()) if (!tiles.has(c.did)) { const t = tile(c); tiles.set(c.did, t); grid.append(t.el) }
    grid.style.setProperty('--n', Math.ceil(Math.sqrt(tiles.size)))
    for (const t of tiles.values()) t.draw()
    mode.replaceChildren(icon(always ? 'stop' : 'play'), always ? 'Rest between detections' : 'Always live')
    const now = Date.now() / 1000
    time.textContent = hm(now)
    date.textContent = new Date().toLocaleDateString([], { weekday: 'long', day: 'numeric', month: 'long' })
    const x = app.state.cameras.flatMap(c => (detectionsOf(c.did)?.list || []).slice(-1).map(x => ({ ...x, c }))).sort((a, b) => b.t - a.t)[0]
    said.textContent = x ? `${kindName(x.k)} at ${x.c.name}, ${ago(x.t)}` : ''
  }
  // Something is seen: that camera wakes up and gets the large place.
  s.on('detections', e => {
    const t = tiles.get(e.did)
    if (!t) return
    t.until = Date.now() + AWAKE * 1000
    t.seen = true
    draw()
  })
  for (const e of ['state', 'cliplist', 'seen', 'order']) s.on(e, draw)
  const timer = setInterval(draw, 1000)
  const wake = () => { d.classList.remove('idle'); clearTimeout(idle); idle = setTimeout(() => d.classList.add('idle'), 4000) }
  d.onpointermove = d.onkeydown = wake

  let lock
  const awake = async () => { try { if (!document.hidden) lock = await navigator.wakeLock?.request('screen') } catch { /* the screen may sleep then */ } }
  const onFull = () => { if (!document.fullscreenElement) d.close() }
  document.addEventListener('visibilitychange', awake)
  d.onclose = () => {
    clearInterval(timer); clearTimeout(idle)
    for (const t of tiles.values()) t.player?.close()
    document.removeEventListener('visibilitychange', awake)
    document.removeEventListener('fullscreenchange', onFull)
    lock?.release().catch(() => {})
    if (document.fullscreenElement) document.exitFullscreen().catch(() => {})
    s.end(); keepToast(d); d.remove()
  }
  document.body.append(d)
  d.showModal()
  draw(); wake(); awake()
  d.requestFullscreen().then(() => document.addEventListener('fullscreenchange', onFull)).catch(() => {})
}
