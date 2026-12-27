// The large player for clips, recordings of the live view, and snapshots.
import { $, h, api, q, on, camera, attempt, ask, toast, cap, clock, longDay, dayOf, length, icon, iconButton, zoomable, snapshot, recall, remember, keepToast, makeFilm, partOf, full as fullEdition } from './util.js'
import { kindName } from './kinds.js'
import { markOf, setMark, saveClips, dropClips, thumb } from './data.js'

const SPEEDS = [.25, .5, 1, 2, 4, 8]
let speed = 1, volume = recall('volume', 1)

// items: clips, or files from the library with { file: true, kind, name, time }.
// opts.gone(item) is called after a file was deleted.
export function view(items, i, opts = {}) {
  const dlg = $('#player')
  dlg.finish?.()
  items = [...items]
  let item, video, cut = null, off = () => {}, turn = 0
  const label = h('div', { className: 'which' })
  const screen = h('div', { className: 'screen', tabIndex: -1 })
  const controls = h('div', { className: 'scrub' }), trimmer = h('div', { className: 'trimmer', hidden: true }), tools = h('div', { className: 'row' })
  const strip = h('div', { className: 'strip', role: 'group', ariaLabel: 'Clips in this list' })
  const prev = iconButton('left', 'Previous (P)', () => show(i - 1)), next = iconButton('right', 'Next (N)', () => show(i + 1))
  const start = x => x.file ? x.time : x.start

  strip.append(...items.length > 1 ? items.map((x, n) => h('button', { title: clock(start(x)), ariaLabel: `Show ${clock(start(x))}`, onclick: () => show(n) },
    x.file ? x.kind === 'snapshot' ? h('img', { src: fileURL(x), alt: '', loading: 'lazy' }) : icon('play') : thumb(x), h('small', {}, clock(start(x)).slice(0, 5)))) : [])
  dlg.replaceChildren(h('div', { className: 'top' }, label, prev, next, iconButton('close', 'Close (Esc)', () => dlg.close())), screen, controls, trimmer, tools, strip)

  function show(n) {
    if (n < 0 || n >= items.length) return
    i = n
    item = items[i]
    const mine = ++turn
    off()
    video = cut = null
    drawTrim()
    prev.disabled = i === 0
    next.disabled = i === items.length - 1
    ;[...strip.children].forEach((b, k) => b.toggleAttribute('aria-current', k === i))
    strip.children[i]?.scrollIntoView({ block: 'nearest', inline: 'center' })
    drawLabel()
    if (item.file && item.kind === 'snapshot') {
      const img = h('img', { className: 'still', alt: `Snapshot from ${clock(item.time)}`, src: fileURL(item), draggable: false })
      stage(img)
      controls.replaceChildren()
      return drawTools()
    }
    const src = item.file ? fileURL(item) : `/api/clip?${q(item.did)}&start=${item.start}`
    const wait = h('p', { className: 'wait' }, item.pc || item.file ? '' : 'Fetching the clip from the memory card…')
    const v = video = h('video', { autoplay: true, src, volume, playsInline: true })
    stage(v, wait)
    v.onloadeddata = () => { wait.textContent = ''; v.playbackRate = speed }
    v.onerror = async () => {
      if (mine !== turn) return
      v.hidden = true
      const r = await fetch(src).catch(() => null)
      const why = r && !r.ok ? cap((await r.json().catch(() => ({}))).error || 'The file could not be read') : 'This browser cannot play the clip. It uses H.265 video, which Google Chrome with hardware acceleration can play.'
      if (mine === turn) wait.textContent = why
    }
    v.onended = () => { if (recall('chain', false)) show(i + 1) }
    off = on('progress', p => { if (p.did === item.did && p.start === item.start && !v.readyState) wait.textContent = `Fetching the clip from the memory card… ${p.percent}%` })
    drawControls(v)
    drawTools()
  }

  // A fresh stage each time, so that the zoom does not carry over.
  function stage(el, ...more) {
    const s = h('div', { className: 'stage' }, el, ...more)
    const z = zoomable(s, el)
    s.onclick = () => { if (video && !z.dragged()) toggle() }
    s.ondblclick = () => z.k > 1 ? z.set(1) : full()
    screen.replaceChildren(s)
  }
  const toggle = () => { if (video) video.paused ? video.play().catch(() => {}) : video.pause() }
  const seek = s => { if (video?.duration) video.currentTime = Math.max(0, Math.min(video.duration - .05, video.currentTime + s)) }
  const step = s => { if (video) { video.pause(); seek(s) } }
  const full = () => document.fullscreenElement ? document.exitFullscreen() : screen.requestFullscreen()

  /* cutting a part out */

  function trim() {
    if (!video?.duration) return toast('Wait for the picture first')
    cut = cut ? null : { a: 0, b: video.duration }
    drawTrim()
    drawTools()
  }
  // Marking a start behind the end, or the other way round, moves both.
  function markCut(end) {
    if (!fullEdition() || !video?.duration) return
    if (!cut) { cut = { a: 0, b: video.duration }; drawTools() }
    const t = video.currentTime
    if (end) { cut.b = Math.max(.5, t); if (cut.a > cut.b - .5) cut.a = Math.max(0, cut.b - .5) }
    else { cut.a = Math.min(t, video.duration - .5); if (cut.b < cut.a + .5) cut.b = video.duration }
    drawTrim()
  }
  const exact = t => `${length(t)}.${Math.floor(t % 1 * 10)}`
  function drawTrim() {
    trimmer.hidden = !cut
    const bar = $('input[type=range]', controls)
    bar?.classList.toggle('cutting', !!cut)
    if (!cut) return
    bar.style.setProperty('--a', cut.a / video.duration * 100 + '%')
    bar.style.setProperty('--b', cut.b / video.duration * 100 + '%')
    const x = item, { a, b } = cut
    trimmer.replaceChildren(
      h('button', { title: 'Begin at the picture shown now (I)', onclick: () => markCut(false) }, 'Start here'), h('span', { className: 'num' }, exact(a)),
      h('button', { title: 'End at the picture shown now (O)', onclick: () => markCut(true) }, 'End here'), h('span', { className: 'num' }, exact(b)),
      h('button', { className: 'quiet', onclick: () => { video.currentTime = a; video.play().catch(() => {}) } }, icon('play'), 'Play this part'), h('span', { className: 'push' }),
      h('button', { className: 'primary', title: 'Keeps the original quality. Some players begin up to a few seconds earlier, at the nearest full picture.', onclick: attempt(async () => { await makeFilm([partOf(x, a, b >= video.duration - .05 ? 0 : b)]); if (item === x) trim() }) }, `Save these ${(b - a).toFixed(1)} s as a film`))
  }

  function drawControls(v) {
    const play = iconButton('pause', 'Play or pause (space)', toggle)
    const now = h('span', { className: 'num' }, '0:00'), all = h('span', { className: 'num dim' }, item.duration ? length(item.duration) : '')
    const bar = h('input', { type: 'range', min: 0, max: 1000, value: 0, step: 1, ariaLabel: 'Position' })
    const fill = () => {
      if (cut && !v.paused && v.currentTime >= cut.b) v.currentTime = cut.a // play the part in a loop
      const k = v.duration ? v.currentTime / v.duration : 0
      bar.value = k * 1000
      bar.style.setProperty('--at', k * 100 + '%')
      now.textContent = length(v.currentTime)
      if (v.duration && isFinite(v.duration)) all.textContent = length(v.duration)
    }
    bar.oninput = () => { if (v.duration) v.currentTime = bar.value / 1000 * v.duration; bar.style.setProperty('--at', bar.value / 10 + '%') }
    v.ontimeupdate = v.onseeked = v.onloadedmetadata = fill
    v.onplay = v.onpause = () => play.replaceChildren(icon(v.paused ? 'play' : 'pause'))
    const mute = iconButton(volume ? 'sound' : 'mute', 'Sound on or off (M)', () => {
      v.volume = volume = volume ? 0 : 1
      remember('volume', volume)
      mute.replaceChildren(icon(volume ? 'sound' : 'mute'))
    })
    mute.id = 'mute'
    controls.replaceChildren(iconButton('frameback', 'One frame back (,)', () => step(-1 / 15)), play, iconButton('framenext', 'One frame on (.)', () => step(1 / 15)),
      now, bar, all, mute,
      h('select', { ariaLabel: 'Speed', title: 'Speed (+ and −)', onchange: e => setSpeed(+e.target.value) }, SPEEDS.map(s => h('option', { value: s, selected: s === speed }, s + '×'))),
      iconButton('full', 'Full screen (F)', full))
  }
  function setSpeed(s) {
    speed = s
    if (video) video.playbackRate = s
    const el = $('select', controls)
    if (el) el.value = s
  }

  function drawLabel() {
    const m = item.file ? {} : markOf(item)
    label.replaceChildren(h('strong', {}, clock(start(item))), h('span', {}, longDay(dayOf(start(item)))), h('span', { className: 'dim' }, camera(item.did)?.name || ''),
      ...(item.kinds || []).map(k => typeof k === 'string' && !item.file ? h('span', { className: 'tag' }, h('i', { className: 'swatch k-' + k }), kindName(k)) : ''),
      m.star ? h('span', { className: 'tag' }, icon('star'), 'Starred') : '')
  }

  function drawTools() {
    const x = item
    const text = (name, label, f, props = {}) => h('button', { type: 'button', onclick: attempt(f), ...props }, icon(name), label)
    const where = x.file ? { kind: x.kind, name: x.name } : { start: x.start }
    const folder = () => text('folder', 'Show in folder', () => api('reveal?' + q(x.did), where))
    const trimButton = () => fullEdition() && text('trim', 'Trim', trim, { className: cut ? 'on' : '', ariaPressed: String(!!cut), title: 'Save a part of this video as a film (I and O mark it)' })
    const gone = () => {
      items.splice(i, 1)
      strip.children[i]?.remove()
      ;[...strip.children].forEach((b, n) => { b.onclick = () => show(n) })
      if (!items.length) return dlg.close()
      show(Math.min(i, items.length - 1))
    }
    if (x.file) {
      return tools.replaceChildren(folder(), x.kind !== 'snapshot' && trimButton() || '', h('span', { className: 'push' }), text('bin', 'Delete', async () => {
        if (!await ask(`Move this ${x.kind} to the recycle bin?`, 'Delete', true)) return
        await api('media/delete?' + q(x.did), { kind: x.kind, name: x.name })
        gone()
        opts.gone?.(x)
      }))
    }
    const m = markOf(x)
    const chain = h('label', { className: 'check' }, h('input', { type: 'checkbox', checked: recall('chain', false), onchange: e => remember('chain', e.target.checked) }), 'Play on')
    chain.title = 'Go on with the next clip when one ends'
    const note = h('input', { type: 'text', className: 'note-field', value: m.note || '', maxLength: 500, placeholder: 'Add a note', ariaLabel: 'Note', onchange: attempt(async () => { await setMark([x], { note: note.value }); toast(note.value.trim() ? 'Note saved' : 'Note removed') }) })
    tools.replaceChildren(
      text('star', m.star ? 'Starred' : 'Star', () => star(x), { className: m.star ? 'on' : '', ariaPressed: String(!!m.star), title: 'Starred clips are copied to this computer and never cleaned up (S)' }),
      text('snap', 'Snapshot', () => snapshot(video, x.did)), trimButton() || '',
      x.pc ? folder() : text('save', 'Save to computer', async () => { await saveClips([x]); x.pc = true; toast('Saving to this computer'); if (item === x) drawTools() }),
      x.pc && text('bin', 'Delete copy', async () => {
        if (!await ask(x.card ? 'Move the copy on this computer to the recycle bin? The clip stays on the memory card.' : 'Move this clip to the recycle bin? It is no longer on the memory card, so this is the only copy.', 'Delete', true)) return
        await dropClips([x])
        x.pc = false
        if (!x.card) return gone()
        if (item === x) { drawTools(); drawLabel() }
      }) || '',
      note, chain)
  }
  const star = attempt(async x => {
    const to = !markOf(x).star
    await setMark([x], { star: to })
    if (to && !x.pc) { x.pc = true; toast('Starred, and copied to this computer') }
    if (item === x) { drawTools(); drawLabel() }
  })

  dlg.onkeydown = e => {
    if (e.ctrlKey || e.altKey || e.metaKey || e.target.matches('input[type=text],select')) return
    if (e.key === ' ' && e.target.matches('button:focus-visible,input[type=checkbox]')) return
    const act = {
      ' ': toggle, k: toggle, ArrowLeft: () => seek(-5), ArrowRight: () => seek(5), ',': () => step(-1 / 15), '.': () => step(1 / 15),
      n: () => show(i + 1), p: () => show(i - 1), f: full, i: () => markCut(false), o: () => markCut(true), m: () => $('#mute', controls)?.click(), s: () => { if (!item.file) star(item) },
      '+': () => setSpeed(SPEEDS[Math.min(SPEEDS.length - 1, SPEEDS.indexOf(speed) + 1)]), '-': () => setSpeed(SPEEDS[Math.max(0, SPEEDS.indexOf(speed) - 1)]),
    }[e.key.length === 1 ? e.key.toLowerCase() : e.key]
    if (!act) return
    e.preventDefault()
    act()
  }
  const finish = dlg.finish = () => { turn++; off(); keepToast(dlg); if (dlg.finish === finish) dlg.finish = null; opts.closed?.() }
  // The event comes late: by then the player may show something else already.
  dlg.onclose = () => { if (!dlg.open) { dlg.finish?.(); dlg.replaceChildren() } }
  if (!dlg.open) dlg.showModal()
  show(i)
  screen.focus()
}
export const fileURL = x => `/api/media/file?${q(x.did)}&kind=${x.kind}&name=${encodeURIComponent(x.name)}`
