// Events: clips of different cameras from the same moment, watched in sync.
import { h, q, camera, clock, hm, length, longDay, dayOf, count, icon, iconButton, attempt, makeFilm, partOf, keepToast, recall, on, brief } from './util.js'
import { kindName } from './kinds.js'
import { thumb, picture } from './data.js'

const NEAR = 60, LONGEST = 600 // seconds

// eventsOf finds runs of clips with less than a minute between them that at
// least two cameras took part in. Oldest first.
export function eventsOf(clips) {
  const out = []
  let e = null
  for (const c of [...clips].sort((a, b) => a.start - b.start)) {
    const end = c.start + c.duration
    if (e && c.start <= e.to + NEAR && end - e.from <= LONGEST) { e.clips.push(c); e.to = Math.max(e.to, end) }
    else out.push(e = { from: c.start, to: end, clips: [c] })
  }
  return out.filter(x => new Set(x.clips.map(c => c.did)).size > 1)
}

const kindsOf = e => [...new Set(e.clips.flatMap(c => c.kinds))]
const didsOf = e => [...new Set(e.clips.map(c => c.did))]

export function eventCard(e) {
  const dids = didsOf(e), kinds = kindsOf(e), names = dids.map(d => camera(d)?.name || '')
  return h('button', { className: 'event', ariaLabel: `Watch the event at ${clock(e.from)}, ${names.join(', ')}${kinds.length ? ', ' + kinds.map(kindName).join(', ') : ''}`, onclick: () => viewEvent(e) },
    h('span', { className: 'mosaic' }, dids.slice(0, 4).map(d => picture(e.clips.find(c => c.did === d)))),
    h('span', { className: 'meta' }, h('strong', { className: 'num' }, `${hm(e.from)}, ${length(e.to - e.from)}`), h('span', { className: 'kinds' }, kinds.map(k => h('span', {}, h('i', { className: 'swatch k-' + k }), kindName(k))))),
    // In the order in which the cameras saw it: often the way someone walked.
    h('span', { className: 'dim cut', title: names.join(' → ') }, dids.map(brief).join(' → ')))
}

// All cameras follow one clock. It waits while a clip is being fetched.
export function viewEvent(e) {
  const dids = didsOf(e), span = e.to - e.from
  let t = 0, playing = true, speed = 1, loud = null, last = performance.now(), waited = 0
  const bar = h('input', { type: 'range', min: 0, max: span, step: .1, value: 0, ariaLabel: 'Position', oninput: () => { t = +bar.value; waited = 0; tick(0) } })
  const now = h('span', { className: 'num' }, clock(e.from))
  const play = iconButton('pause', 'Play or pause (space)', () => toggle())
  const rates = [.5, 1, 2, 4]
  const rate = h('select', { ariaLabel: 'Speed', onchange: () => { speed = +rate.value; for (const x of tiles) for (const v of x.videos.values()) v.playbackRate = speed } }, rates.map(s => h('option', { value: s, selected: s === 1 }, s + '×')))

  const tiles = dids.map(did => {
    const clips = e.clips.filter(c => c.did === did), videos = new Map()
    const stage = h('div', { className: 'stage' }), note = h('p', { className: 'note' }), still = thumb(clips[0], { className: 'still dimmed' })
    const sound = iconButton('mute', 'Hear this camera', () => { loud = loud === did ? null : did; drawSound() })
    stage.append(still, note)
    const el = h('section', { className: 'cam', ariaLabel: camera(did)?.name }, stage, h('div', { className: 'info' }, h('h2', {}, camera(did)?.name || ''), h('span', { className: 'push' }), sound))
    // Only what is needed soon is fetched: clips come from the memory card.
    const load = c => {
      if (videos.has(c)) return videos.get(c)
      const v = h('video', { src: `/api/clip?${q(did)}&start=${c.start}`, preload: 'auto', muted: true, playsInline: true, hidden: true })
      v.muted = loud !== did
      v.volume = recall('volume', 1) || 1
      v.onloadeddata = () => { v.playbackRate = speed }
      v.onerror = () => { v.failed = true }
      videos.set(c, v)
      stage.prepend(v)
      return v
    }
    return { did, clips, videos, stage, note, still, sound, load, percent: '' }
  })
  const lanes = h('div', { className: 'ribbon' }, tiles.map(x => {
    const track = h('div', { className: 'track' }, x.clips.map(c => h('i', { className: c.kinds.length ? 'k-' + c.kinds[0] : '', title: clock(c.start), style: `left:${(c.start - e.from) / span * 100}%;width:${c.duration / span * 100}%` })), h('span', { className: 'now' }))
    track.onpointerdown = p => { const r = track.getBoundingClientRect(); t = Math.max(0, Math.min(span, (p.clientX - r.left) / r.width * span)); waited = 0; tick(0) }
    x.head = track.lastChild
    return h('div', { className: 'lane' }, h('span', { className: 'cut', title: camera(x.did)?.name || '' }, brief(x.did)), track)
  }))
  const toggle = () => { if (!playing && t >= span - .05) t = 0; playing = !playing; play.replaceChildren(icon(playing ? 'pause' : 'play')); tick(0) }
  const drawSound = () => { for (const x of tiles) { const on = loud === x.did; x.sound.replaceChildren(icon(on ? 'sound' : 'mute')); x.sound.classList.toggle('on', on); x.sound.ariaPressed = String(on); for (const v of x.videos.values()) v.muted = !on } }
  const jump = by => { t = Math.max(0, Math.min(span, t + by)); waited = 0; tick(0) }

  function tick(dt) {
    const at = e.from + t
    const plan = tiles.map(x => {
      const c = x.clips.findLast(c => c.start <= at && at < c.start + c.duration), v = c && x.load(c)
      // A clip can be a little shorter than the list says.
      const over = v && v.duration && at - c.start > v.duration - .1
      const soon = x.clips.find(c => c.start > at)
      if (soon && soon.start - at < 8) x.load(soon)
      return { x, c, v, over, late: !!v && !v.failed && !over && (v.readyState < 2 || v.seeking) }
    })
    const late = plan.some(p => p.late)
    waited = late ? waited + dt : 0
    // A clip that does not arrive must not hold up the others for ever.
    const go = playing && !(late && waited < 90)
    for (const { x, c, v, over, late: slow } of plan) {
      for (const o of x.videos.values()) if (o !== v) { o.hidden = true; if (!o.paused) o.pause() }
      const show = !!v && !v.failed && !over && v.readyState >= 2
      if (v) v.hidden = !show
      x.still.hidden = show
      const say = !v || over ? 'Not filming at this moment' : v.failed ? 'This clip could not be played' : v.readyState < 2 ? `Fetching the clip…${x.percent}` : ''
      if (x.note.textContent !== say) x.note.textContent = say
      if (!v || v.failed || over || !v.duration) continue
      const want = at - c.start
      if (!v.seeking && Math.abs(v.currentTime - want) > (go && !v.paused ? .35 * Math.max(1, speed) : .06)) v.currentTime = want
      if (go && !slow) { if (v.paused) v.play().catch(() => {}) } else if (!v.paused) v.pause()
    }
    if (go) {
      t += dt * speed
      // Nobody filmed for a while: go on with the next clip.
      if (!plan.some(p => p.c)) { const next = Math.min(...e.clips.filter(c => c.start > at).map(c => c.start)); if (isFinite(next)) t = Math.max(t, next - e.from) }
      if (t >= span) { t = span; playing = false; play.replaceChildren(icon('play')) }
    }
    bar.value = t
    bar.style.setProperty('--at', t / span * 100 + '%')
    now.textContent = clock(e.from + t)
    for (const x of tiles) x.head.style.left = t / span * 100 + '%'
  }

  const kinds = kindsOf(e)
  const d = h('dialog', { className: 'together', ariaLabel: 'Event' },
    h('div', { className: 'top' }, h('div', { className: 'which' }, h('strong', {}, clock(e.from)), h('span', {}, longDay(dayOf(e.from))), h('span', { className: 'dim' }, `${count(dids.length, 'camera')}, ${count(e.clips.length, 'clip')}`),
      kinds.map(k => h('span', { className: 'tag' }, h('i', { className: 'swatch k-' + k }), kindName(k)))), iconButton('close', 'Close (Esc)', () => d.close())),
    h('div', { className: 'wall n' + Math.min(tiles.length, 4), tabIndex: -1 }, tiles.map(x => x.stage.parentNode)),
    h('div', { className: 'scrub' }, play, now, bar, rate, iconButton('full', 'Full screen (F)', () => full())),
    lanes,
    h('div', { className: 'row' }, h('button', { title: 'One after the other, in the order they began', onclick: attempt(() => makeFilm(e.clips.map(c => partOf(c)))) }, icon('film'), 'Make a film of it'), h('span', { className: 'dim' }, 'Click a lane to jump there.')))
  const full = () => document.fullscreenElement ? document.exitFullscreen() : d.requestFullscreen()
  d.onkeydown = k => {
    if (k.ctrlKey || k.altKey || k.metaKey || k.target.matches('select')) return
    if (k.key === ' ' && k.target.matches('button:focus-visible')) return
    const act = { ' ': toggle, ArrowLeft: () => jump(-5), ArrowRight: () => jump(5), f: full }[k.key]
    if (act) { k.preventDefault(); act() }
  }
  const off = on('progress', p => { const x = tiles.find(x => x.did === p.did); if (x) x.percent = ` ${p.percent}%` })
  let frame = 0
  // A timer goes on in a covered window, where animation frames stop.
  const timer = setInterval(() => { const n = performance.now(); if (n - last > 200) step(n) }, 250)
  const step = n => { const dt = Math.min(1, (n - last) / 1000); last = n; tick(dt) }
  const loop = () => { step(performance.now()); frame = requestAnimationFrame(loop) }
  d.onclose = () => {
    cancelAnimationFrame(frame); clearInterval(timer); off(); keepToast(d)
    for (const x of tiles) for (const v of x.videos.values()) { v.pause(); v.removeAttribute('src'); v.load() } // ends the download
    d.remove()
  }
  document.body.append(d)
  d.showModal()
  d.querySelector('.wall').focus()
  loop()
}
