// The live view: all cameras, and beside them what they saw last.
import { app, h, api, q, on, scope, camera, attempt, toast, ask, cap, pad, ago, clock, count, icon, iconButton, zoomable, grab, snapshot, recall, remember, findCameras, isLow, emit, dayOf, full, brief } from './util.js'
import { LivePlayer } from './live.js'
import { KINDS, kindName } from './kinds.js'
import { clipsOf, everyClip, detectionsOf, picture, thumb, isOdd, markOf } from './data.js'
import { drawControls } from './controls.js'
import { view } from './viewer.js'
import { openScreen } from './screen.js'

let focus = null
export const focusOn = did => { focus = did }
export const ordered = () => {
  const order = recall('order', []), at = c => { const i = order.indexOf(c.did); return i < 0 ? 99 : i }
  return [...app.state.cameras].sort((a, b) => at(a) - at(b))
}

function facts(c) {
  const s = c.status || {}
  return [
    c.place?.room && ['', c.place.room],
    !c.online && ['low', 'Offline'],
    s.battery != null && [isLow(c) ? 'low' : '', `Battery ${s.battery}%${s.charging === 'solar' ? ', solar charging' : s.charging ? ', charging' : ''}`],
    s.motion === false && ['low', 'Motion detection off'],
    s.cardOk === false && ['low', 'Memory card problem'],
    s.signal != null && ['', `Signal ${s.signal} dBm`],
  ].filter(Boolean)
}
const QUICK = ['light', 'brightness', 'warn', 'autowarn', 'motion', 'night']

export function wallView(main) {
  const s = scope()
  const wall = h('div', { className: 'wall' })
  const tiles = new Map()

  function tile(c) {
    const did = c.did
    let player = null, muted = true, phase = '', quick = null, stats = null, factText = ''
    const video = h('video', { muted: true, playsInline: true, autoplay: true, hidden: true })
    const poster = h('span', { className: 'poster', hidden: true })
    const note = h('p', { className: 'note', role: 'status' })
    const start = h('button', { className: 'start primary', onclick: () => play() }, icon('play'), 'Watch live')
    const badge = h('div', { className: 'badge' })
    const live = h('button', { className: 'tolive', hidden: true, onclick: () => { player?.toLive(); draw() } }, 'Back to live')
    const stage = h('div', { className: 'stage' }, poster, video, badge, note, start, live)
    const title = h('h2'), fact = h('div', { className: 'facts' })
    const zoom = zoomable(stage, video, () => draw())

    const btn = (name, hint, f, cls = '') => iconButton(name, hint, attempt(f), { className: cls })
    const bStop = btn('stop', 'Stop, so that the camera can sleep', () => stop())
    const bSound = btn('mute', 'Sound', () => { muted = !muted; video.muted = muted; draw() })
    const bSnap = btn('snap', 'Save a snapshot', () => snapshot(video, did))
    const bRec = btn('record', 'Record to this computer', record, 'rec')
    const bBack = btn('back15', 'Look back 15 seconds', () => { player.back(15); draw() })
    const bTalk = btn('mic', 'Speak through the camera (experimental)', talk)
    const bQuick = btn('tune', 'Light, siren, picture and quality', () => quick ? closeQuick() : openQuick())
    const bPip = btn('pip', 'Keep on top of other windows', () => document.pictureInPictureElement === video ? document.exitPictureInPicture() : video.requestPictureInPicture())
    const bFull = btn('full', 'Full screen', () => document.fullscreenElement ? document.exitFullscreen() : stage.requestFullscreen())
    const bFocus = btn('big', 'Enlarge', () => { focus = focus === did ? null : did; arrange() })
    const tools = h('div', { className: 'tools' }, bStop, bSound, bBack, bSnap, bRec, bTalk, h('span', { className: 'push' }), bQuick, bPip, bFocus, bFull)
    const el = h('section', { className: 'cam', ariaLabel: c.name }, stage, h('div', { className: 'info' }, h('button', { className: 'name', title: 'Enlarge', onclick: () => bFocus.click() }, title), fact), tools)
    let quality = 0, look = recall('look', {})[did] || { b: 100, c: 100 }
    const drawLook = () => { video.style.filter = look.b === 100 && look.c === 100 ? '' : `brightness(${look.b}%) contrast(${look.c}%)` }
    drawLook()

    function play() {
      if (player) return
      video.hidden = false
      player = new LivePlayer(video, did, {
        state: p => {
          phase = p
          if (p === 'live') setTimeout(() => { if (phase === 'live') poster.hidden = true }, 300)
          draw()
        },
        talk: (on, err) => { if (err) toast(err); bTalk.classList.toggle('on', on) },
      })
      player.quality = quality
      stats = { at: performance.now(), bytes: 0, frames: 0, text: '' }
      draw()
    }
    function stop() {
      if (!player) return
      const shot = grab(video, 960)
      if (shot) poster.replaceChildren(shot)
      player.close()
      player = null
      phase = ''
      video.hidden = true
      poster.hidden = !poster.childNodes.length
      zoom.set(1)
      draw()
    }
    async function record() {
      const on = !camera(did).recording
      await api('record?' + q(did), { on })
      toast(on ? 'Recording. It continues if you leave this view.' : 'Recording saved', on ? null : { label: 'Open library', run: () => app.go('library') })
    }
    async function talk() {
      if (player?.mic) { player.stopTalk(); bTalk.classList.remove('on') } else await player.startTalk()
    }

    function closeQuick() { quick?.remove(); quick = null; bQuick.classList.remove('on'); bQuick.setAttribute('aria-expanded', 'false') }
    function openQuick() {
      const list = h('div', {}, h('p', { className: 'dim' }, 'Reading settings…'))
      const slide = (label, key) => {
        const out = h('span', { className: 'num' }, look[key] + '%')
        const r = h('input', { type: 'range', min: 50, max: 200, value: look[key], ariaLabel: label + ' on this screen', oninput: () => { look = { ...look, [key]: +r.value }; out.textContent = r.value + '%'; drawLook(); remember('look', { ...recall('look', {}), [did]: look }) } })
        return h('div', { className: 'opt' }, h('span', {}, label), h('div', { className: 'set' }, out, r))
      }
      const place = by => () => {
        const all = ordered().map(c => c.did), i = all.indexOf(did), j = i + by
        if (j < 0 || j >= all.length) return
        ;[all[i], all[j]] = [all[j], all[i]]
        remember('order', all); sync(); emit('order')
      }
      quick = h('div', { className: 'quick', role: 'group', ariaLabel: `Quick settings, ${camera(did).name}` },
        h('div', { className: 'row' }, h('strong', {}, 'Camera'), h('span', { className: 'push' }), iconButton('close', 'Close', closeQuick)), list,
        h('strong', {}, 'This screen'),
        h('div', { className: 'opt' }, h('span', {}, 'Quality'), h('select', { ariaLabel: 'Picture quality', onchange: e => { quality = +e.target.value; player?.setQuality(quality) } },
          [[0, 'Automatic'], [3, 'High'], [1, 'Low']].map(([v, t]) => h('option', { value: v, selected: v === quality }, t)))),
        slide('Brighten', 'b'), slide('Contrast', 'c'),
        app.state.cameras.length > 1 && h('div', { className: 'opt' }, h('span', {}, 'Position'), h('div', { className: 'set' }, iconButton('left', 'Move earlier', place(-1)), iconButton('right', 'Move later', place(1)))))
      quick.addEventListener('dblclick', e => e.stopPropagation())
      stage.append(quick)
      bQuick.classList.add('on'); bQuick.setAttribute('aria-expanded', 'true')
      const mine = quick
      api('controls?' + q(did)).then(cs => {
        if (quick !== mine) return
        cs = QUICK.map(k => cs.find(x => x.key === k)).filter(Boolean)
        list.replaceChildren(...drawControls(camera(did), cs, { flat: true }))
      }).catch(e => list.replaceChildren(h('p', { className: 'bad' }, cap(e.message))))
    }

    stage.addEventListener('dblclick', e => { if (player && !e.target.closest('button')) zoom.k > 1 ? zoom.set(1) : bFull.click() })

    function measure() {
      if (!player || !stats) return
      const now = performance.now(), dt = (now - stats.at) / 1000
      if (dt < 1.8) return
      const frames = video.getVideoPlaybackQuality?.().totalVideoFrames || 0
      stats.text = video.videoHeight ? `${video.videoWidth}×${video.videoHeight}, ${Math.max(0, Math.round((frames - stats.frames) / dt))} fps, ${((player.bytes - stats.bytes) * 8 / dt / 1e6).toFixed(1)} Mbit/s` : ''
      Object.assign(stats, { at: now, bytes: player.bytes, frames })
    }

    function draw() {
      const c = camera(did)
      if (!c) return
      title.textContent = c.name
      const text = JSON.stringify(facts(c))
      if (text !== factText) { factText = text; fact.replaceChildren(...facts(c).map(([cls, t]) => h('span', { className: cls }, t))) }
      const busy = !!player
      el.classList.toggle('playing', busy)
      start.hidden = busy
      for (const b of [bStop, bSound, bBack, bSnap, bTalk, bPip, bFull]) b.hidden = !busy
      for (const b of [bSnap, bTalk, bPip, bBack]) b.disabled = phase !== 'live'
      bSound.classList.toggle('on', !muted)
      swap(bSound, muted ? 'mute' : 'sound', muted ? 'Sound is off' : 'Sound is on')
      bRec.classList.toggle('on', !!c.recording)
      swap(bRec, c.recording ? 'stop' : 'record', c.recording ? 'Stop recording' : 'Record to this computer')
      swap(bFocus, focus === did ? 'grid' : 'big', focus === did ? 'Show all cameras' : 'Enlarge')
      bFocus.hidden = app.state.cameras.length < 2
      const say = !busy ? '' : /^(error|failed): /.test(phase) ? cap(phase.replace(/^\w+: /, '')) + (phase.startsWith('failed') || phase.includes('browser') ? '.' : '. Trying again…')
        : { connecting: 'Connecting…', asleep: 'Waking the camera. This can take up to a minute…', waking: 'Waking the camera…' }[phase] || ''
      if (note.textContent !== say) note.textContent = say
      const secs = c.recording ? Math.max(0, Math.round(Date.now() / 1000 - c.recording)) : 0
      const behind = busy && player.behind
      live.hidden = !behind
      measure()
      badge.replaceChildren(...[
        busy && phase === 'live' && stats?.text && focus === did && h('span', { className: 'num' }, stats.text),
        zoom.k > 1 && h('span', { className: 'num' }, zoom.k.toFixed(1) + '×'),
        c.recording && h('span', { className: 'r num' }, `Recording ${Math.floor(secs / 60)}:${pad(secs % 60)}`),
        phase === 'live' && (behind ? h('span', { className: 'num' }, `${Math.round(player.lag)} s behind`) : h('span', { className: 'l' }, 'Live')),
      ].filter(Boolean))
    }
    // The newest clip's picture shows where the camera points without waking it.
    let posterOf = 0
    function newest() {
      const last = clipsOf(did).list.filter(x => x.card).at(-1)
      if (!last || last.start === posterOf || phase === 'live') return
      posterOf = last.start
      const img = thumb(last)
      img.onload = () => { if (phase !== 'live') { poster.replaceChildren(img); poster.hidden = false } }
      if (!img.src) { poster.replaceChildren(img); poster.hidden = false }
    }
    newest()
    draw()
    return { el, draw, play, stop, newest, get playing() { return !!player }, video }
  }

  function arrange() {
    const solo = focus && tiles.has(focus)
    wall.classList.toggle('solo', !!solo)
    main.classList.toggle('has-solo', !!solo)
    for (const [did, t] of tiles) { t.el.classList.toggle('focus', did === focus); t.draw() }
  }
  function sync() {
    for (const [did, t] of tiles) if (!camera(did)) { t.stop(); t.el.remove(); tiles.delete(did) } else t.draw()
    ordered().forEach((c, i) => {
      if (!tiles.has(c.did)) tiles.set(c.did, tile(c))
      const el = tiles.get(c.did).el
      el.style.order = i // moving the element itself would interrupt the video
      if (!el.isConnected) wall.append(el)
    })
    arrange()
    all.hidden = app.state.cameras.length < 2
    screen.hidden = !full() || !app.state.cameras.length
    aside.hidden = empty.hidden = app.state.cameras.length > 0
    aside.hidden = !app.state.cameras.length
    empty.textContent = app.state.looking ? 'Looking for your cameras…' : 'No cameras found. Add a new or reset camera in the Mi Home app first, with the account used here.'
    const now = Date.now() / 1000
    const list = (app.state.problems || []).filter(p => camera(p.did))
    alarms.hidden = !list.length
    const text = JSON.stringify(list)
    if (alarms.text !== text) {
      alarms.text = text
      alarms.replaceChildren(...list.map(p => h('button', { onclick: () => app.go('power', p.did) }, h('strong', {}, camera(p.did).name), ` ${p.text}${p.kind === 'sun' ? '. The battery may run down' : ''}`,
        h('span', { className: 'dim' }, now - p.since > 3600 ? ` since ${ago(p.since)}` : ''))))
    }
    label()
  }

  /* what happened */

  function drawLatest() {
    const list = everyClip().sort((a, b) => b.start - a.start).slice(0, 14)
    const items = list.map((c, i) => {
      const what = c.kinds.map(kindName).join(', ') || 'Motion'
      return h('button', { onclick: () => { const asc = list.toReversed(); view(asc, asc.length - 1 - i) }, ariaLabel: `Play ${what}, ${camera(c.did)?.name}, ${ago(c.start)}` },
        picture(c), h('span', { className: 'words' },
          h('strong', {}, c.kinds.length ? h('i', { className: 'swatch k-' + c.kinds[0] }) : '', what, markOf(c).star ? icon('star') : ''),
          h('span', { className: 'num', title: clock(c.start) }, ago(c.start)), h('span', { className: 'dim cut', title: camera(c.did)?.name || '' }, brief(c.did)),
          isOdd(c) && h('span', { className: 'odd-tag' }, 'Unusual hour')))
    })
    const busy = app.state.cameras.some(c => clipsOf(c.did).loading)
    latest.replaceChildren(...items.length ? items : [h('p', { className: 'dim' }, busy ? 'Reading the memory cards…' : 'No clips yet.')])
  }
  // Today so far, next to how many there usually are by this time of day.
  function drawToday() {
    const now = new Date(), today = dayOf(now / 1000), minutes = now.getHours() * 60 + now.getMinutes()
    const tally = {}
    let usual = 0, first = Infinity
    for (const c of app.state.cameras) for (const x of detectionsOf(c.did)?.list || []) {
      const d = new Date(x.t * 1000), days = Math.round((new Date(now).setHours(12, 0, 0, 0) - new Date(d).setHours(12, 0, 0, 0)) / 864e5)
      first = Math.min(first, x.t)
      if (dayOf(x.t) === today) tally[x.k] = (tally[x.k] || 0) + 1
      else if (days <= 14 && d.getHours() * 60 + d.getMinutes() <= minutes) usual++
    }
    if (!app.state.cameras.some(c => detectionsOf(c.did))) return
    const parts = KINDS.filter(([k]) => tally[k]).map(([k, one, many]) => count(tally[k], one.toLowerCase(), many.toLowerCase()))
    const said = parts.length > 1 ? parts.slice(0, -1).join(', ') + ' and ' + parts.at(-1) : parts[0]
    today_.textContent = (said ? said + ' today' : 'Nothing recognised today') + (full() && now / 1000 - first > 14 * 86400 ? `, usually ${Math.round(usual / 14)} by this time` : '')
  }

  const today_ = h('p', { className: 'dim' })
  const latest = h('div', { className: 'latest' })
  const aside = h('aside', { ariaLabel: 'Latest clips' }, h('div', { className: 'row' }, h('h2', {}, 'Latest'), h('span', { className: 'push' }), h('button', { className: 'quiet', onclick: () => app.go('clips') }, 'All recordings')), latest)
  const alarms = h('div', { className: 'alarms', hidden: true })
  const all = h('button', { onclick: () => {
    const on = [...tiles.values()].some(t => t.playing)
    for (const t of tiles.values()) on ? t.stop() : t.play()
    label()
  } })
  let labelled
  const label = () => {
    const on = [...tiles.values()].some(t => t.playing)
    if (on !== labelled) { labelled = on; all.replaceChildren(icon(on ? 'stop' : 'play'), on ? 'Stop all' : 'Watch all') }
  }
  const find = h('button', { title: 'Look for cameras that were added, reset or moved', onclick: attempt(findCameras) }, icon('refresh'), 'Find cameras')
  const screen = h('button', { title: 'Fill a screen with the cameras and a clock', onclick: openScreen }, icon('screen'), 'Wall')
  const empty = h('p', { className: 'empty' })
  main.replaceChildren(h('header', { className: 'head' }, h('div', {}, h('h1', {}, 'Live'), today_), h('span', { className: 'push' }), find, screen, all),
    alarms, h('div', { className: 'live-split' }, h('div', { className: 'live-main' }, empty, wall), aside))
  sync(); drawLatest(); drawToday()

  const second = setInterval(() => { for (const t of tiles.values()) t.draw(); label() }, 1000)
  const minute = setInterval(() => { drawLatest(); drawToday() }, 60000)
  s.add(() => { clearInterval(second); clearInterval(minute) })

  // A hidden window should not drain camera batteries.
  let hideTimer, paused = []
  const onHide = () => {
    clearTimeout(hideTimer)
    if (!document.hidden) { paused.forEach(t => t.play()); paused = []; return }
    hideTimer = setTimeout(() => {
      paused = [...tiles.values()].filter(t => t.playing && document.pictureInPictureElement !== t.video)
      paused.forEach(t => t.stop())
    }, 120000)
  }
  document.addEventListener('visibilitychange', onHide)
  const onKey = e => { if (e.key === 'Escape' && focus && !document.fullscreenElement && !document.querySelector('dialog[open]')) { focus = null; arrange() } }
  document.addEventListener('keydown', onKey)
  s.add(() => {
    clearTimeout(hideTimer)
    document.removeEventListener('visibilitychange', onHide)
    document.removeEventListener('keydown', onKey)
    for (const t of tiles.values()) t.stop()
    main.classList.remove('has-solo')
  })
  s.on('stopall', () => { for (const t of tiles.values()) t.stop(); label() })
  s.on('state', sync)
  s.on('cliplist', did => { tiles.get(did)?.newest(); drawLatest() })
  s.on('seen', () => { drawToday(); drawLatest() })
  s.on('marked', drawLatest)
  s.on('focus', did => { focus = did; arrange(); if (did && main.scrollTop) main.scrollTop = 0 })
  s.on('play', did => { tiles.get(did)?.play(); label() })
  s.on('watchall', () => { for (const t of tiles.values()) t.play(); label() })
  return s.end
}
// Replacing the icon only when it changes keeps a click in progress intact.
function swap(b, name, label) {
  if (b.shown === name + label) return
  b.shown = name + label
  b.replaceChildren(icon(name))
  b.title = label
  b.ariaLabel = label
}
