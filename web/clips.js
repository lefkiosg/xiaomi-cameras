// Recordings: clips of all cameras by day, starred ones, and search.
import { app, h, api, scope, camera, attempt, ask, toast, cap, clock, dayOf, keyOf, noon, nearDay, shortDay, longDay, pad, count, length, icon, iconButton, q, makeFilm, partOf, full, brief } from './util.js'
import { KINDS, kindName } from './kinds.js'
import { clipsOf, everyClip, reloadClips, completeClips, picture, markOf, setMark, saveClips, dropClips, isOdd } from './data.js'
import { ribbon } from './ribbon.js'
import { ordered } from './wall.js'
import { view } from './viewer.js'
import { eventsOf, eventCard } from './events.js'

let day = null, month = null, kind = '', mode = 'days', wanted = null, asked = ''
const off = new Set() // cameras that are not shown
export function showDay(d) { day = d; month = null; mode = 'days' }
export function showClip(did, t) { wanted = { did, t }; off.delete(did); kind = ''; mode = 'days'; day = dayOf(t); month = null }
export function showEvents() { mode = 'events' }
export function searchFor(text) { mode = 'search'; asked = text }

const fits = c => !kind || (kind === 'other' ? !c.kinds.length : c.kinds.includes(kind))

export function clipsView(main) {
  const s = scope()
  let found = null, turn = 0, picking = false, many = 60, picked = new Map(), last = null, shown = []
  const idOf = c => c.did + '/' + c.start

  const words = h('input', { type: 'search', placeholder: 'Describe a clip, such as “white van”', ariaLabel: 'Search clips by describing them', maxLength: 200, value: mode === 'search' ? asked : '' })
  words.oninput = () => { if (!words.value && mode === 'search') setMode('days') }
  const seek = h('form', { className: 'seek', role: 'search', onsubmit: e => { e.preventDefault(); if (words.value.trim()) search(words.value.trim()) } }, icon('search'), words)
  seek.hidden = !full()
  const check = h('button', { onclick: () => reloadClips('force') }, icon('refresh'), 'Check for new clips')
  const side = h('aside', { className: 'filters', ariaLabel: 'Filter' }), body = h('div', { className: 'found' })
  const bulk = h('div', { className: 'bulk', role: 'toolbar', ariaLabel: 'Selected clips', hidden: true })
  main.replaceChildren(h('header', { className: 'head' }, h('div', {}, h('h1', {}, 'Recordings')), seek, h('span', { className: 'push' }), check), h('div', { className: 'browse' }, side, body), bulk)

  const setMode = m => { mode = m; if (m !== 'search') { words.value = ''; found = null; turn++ } picked.clear(); picking = false; draw() }
  const pool = () => everyClip().filter(c => !off.has(c.did) && fits(c))
  const starred = () => pool().filter(c => markOf(c).star).sort((a, b) => b.start - a.start)

  async function search(text) {
    mode = 'search'; asked = words.value = text
    picked.clear()
    if (!app.state.search?.ready) { found = { setup: true }; return draw() }
    if (kind === 'other') kind = ''
    const mine = ++turn
    found = { text, busy: true, list: [] }
    draw()
    try {
      const list = await api(`search?q=${encodeURIComponent(text)}&kind=${kind}`)
      if (mine === turn) found = { text, list: list.filter(c => camera(c.did)) }
    } catch (e) { if (mine === turn) found = { text, list: [], error: e.message } }
    if (mine === turn && !s.dead) draw()
  }

  /* the left side */

  function calendar(all) {
    const per = new Map()
    for (const c of all) { const d = dayOf(c.start); per.set(d, (per.get(d) || 0) + 1) }
    const m = noon((month || (day || keyOf(new Date())).slice(0, 7)) + '-01'), most = Math.max(1, ...per.values())
    const move = by => () => { const d = new Date(m); d.setMonth(d.getMonth() + by); month = keyOf(d).slice(0, 7); drawSide() }
    const names = [...per.keys()].sort(), key = keyOf(m).slice(0, 7), now = keyOf(new Date())
    const first = new Intl.Locale(navigator.language).getWeekInfo?.().firstDay ?? 1
    const lead = (m.getDay() - first % 7 + 7) % 7, n = new Date(m.getFullYear(), m.getMonth() + 1, 0).getDate()
    const week = Array.from({ length: 7 }, (_, i) => new Date(2024, 0, 7 + (first + i) % 7, 12).toLocaleDateString([], { weekday: 'narrow' }))
    return h('div', { className: 'calendar' },
      h('div', { className: 'row' }, h('strong', {}, m.toLocaleDateString([], { month: 'long', year: 'numeric' })), h('span', { className: 'push' }),
        iconButton('left', 'Earlier month', move(-1), { disabled: !names.length || names[0].slice(0, 7) >= key }), iconButton('right', 'Later month', move(1), { disabled: key >= now.slice(0, 7) })),
      h('div', { className: 'days' }, week.map(w => h('span', { ariaHidden: 'true' }, w)), Array.from({ length: lead }, () => h('span')),
        Array.from({ length: n }, (_, i) => {
          const d = `${key}-${pad(i + 1)}`, k = per.get(d) || 0
          return h('button', { disabled: !k, className: d === now ? 'today' : '', ariaPressed: String(mode === 'days' && d === day), ariaLabel: `${longDay(d)}, ${count(k, 'clip')}`, title: k ? count(k, 'clip') : '', onclick: () => { day = d; setMode('days'); main.scrollTop = 0 } },
            i + 1, h('i', { style: `width:${k ? 20 + 80 * k / most : 0}%` }))
        })))
  }
  function drawSide() {
    const all = everyClip(), visible = all.filter(c => !off.has(c.did))
    const list = mode === 'days' ? visible.filter(c => dayOf(c.start) === day) : mode === 'stars' ? visible.filter(c => markOf(c).star) : null
    const together = full() && app.state.cameras.length > 1 ? eventsOf(all).length : 0
    const n = k => { if (!list) return ''; const old = kind; kind = k; const v = list.filter(fits).length; kind = old; return v }
    const pick = (on, label, f, extra, sw) => h('button', { className: 'pick', ariaPressed: String(on), onclick: f }, sw || '', h('span', { className: 'cut' }, label), h('small', { className: 'num' }, extra))
    const setKind = k => () => { kind = k; mode === 'search' && found && !found.setup ? search(asked) : draw() }
    const kinds = KINDS.filter(([k]) => kind === k || all.some(c => c.kinds.includes(k)))
    side.replaceChildren(
      calendar(pool()),
      h('div', { className: 'picks' }, pick(mode === 'stars', 'Starred', () => setMode(mode === 'stars' ? 'days' : 'stars'), all.filter(c => markOf(c).star).length, icon('star')),
        full() && app.state.cameras.length > 1 && pick(mode === 'events', 'Events', () => setMode(mode === 'events' ? 'days' : 'events'), together, icon('events')) || ''),
      app.state.cameras.length > 1 && h('div', { className: 'picks', role: 'group', ariaLabel: 'Cameras' }, h('h3', {}, 'Cameras'), ordered().map(c => {
        const v = clipsOf(c.did)
        return h('label', { className: 'pick' }, h('input', { type: 'checkbox', checked: !off.has(c.did), onchange: e => { e.target.checked ? off.delete(c.did) : off.add(c.did); draw() } }), h('span', { className: 'cut', title: c.name }, brief(c.did)),
          h('small', { className: 'num' }, v.loading ? 'reading' : v.error ? 'not reached' : ''))
      })) || '',
      h('div', { className: 'picks', role: 'group', ariaLabel: 'What was recognised' }, h('h3', {}, 'Recognised'), pick(!kind, 'Everything', setKind(''), n('')),
        kinds.map(([k, , many]) => pick(kind === k, many, setKind(k), n(k), h('i', { className: 'swatch k-' + k }))),
        mode !== 'search' && pick(kind === 'other', 'Not labelled', setKind('other'), n('other'), h('i', { className: 'swatch k-other' }))))
  }

  /* clips */

  function card(c, list, full) {
    const m = markOf(c), what = c.kinds.map(kindName).join(', '), cam = camera(c.did)?.name || '', on = picked.has(idOf(c))
    const box = h('input', { type: 'checkbox', checked: on, ariaLabel: `Select the clip from ${clock(c.start)}` })
    box.onclick = e => { select(c, list, box.checked, e.shiftKey) }
    return h('div', { className: 'clip' + (on ? ' picked' : '') },
      h('button', { className: 'open', ariaLabel: `Play clip from ${full ? longDay(dayOf(c.start)) + ', ' : ''}${clock(c.start)}, ${cam}${what && ', ' + what}`, onclick: e => picking || e.ctrlKey ? select(c, list, !picked.has(idOf(c)), e.shiftKey) : play(c, list) },
        picture(c),
        h('span', { className: 'meta' }, h('strong', { className: 'num' }, clock(c.start)), h('span', { className: 'kinds' }, c.kinds.map(k => h('span', {}, h('i', { className: 'swatch k-' + k }), kindName(k))))),
        h('span', { className: 'dim cut', title: cam }, full ? `${shortDay(dayOf(c.start))}, ${brief(c.did)}` : brief(c.did)),
        m.note && h('span', { className: 'cut', title: m.note }, m.note),
        isOdd(c) && h('span', { className: 'odd-tag' }, 'Unusual hour')),
      h('span', { className: 'on-pic num' }, c.pc ? h('span', { title: 'Saved on this computer' }, icon('save')) : '', length(c.duration)),
      box,
      iconButton('star', m.star ? 'Remove the star' : 'Star: copy to this computer and always keep', attempt(async () => { await setMark([c], { star: !m.star }) }), { className: 'stars' + (m.star ? ' on' : ''), ariaPressed: String(!!m.star) }))
  }
  function select(c, list, to, range) {
    let some = [c]
    if (range && last) { const a = list.indexOf(last), b = list.indexOf(c); if (a >= 0 && b >= 0) some = list.slice(Math.min(a, b), Math.max(a, b) + 1) }
    for (const x of some) to ? picked.set(idOf(x), x) : picked.delete(idOf(x))
    last = c
    picking = picked.size > 0
    draw()
  }
  function drawBulk() {
    bulk.hidden = !picked.size
    if (!picked.size) return
    const list = [...picked.values()], fresh = list.filter(c => !c.pc), saved = list.filter(c => c.pc), un = list.some(c => !markOf(c).star)
    const done = () => { picked.clear(); picking = false; draw() }
    const act = (name, label, f, props) => h('button', { onclick: attempt(async () => { if (await f() !== false) done() }), ...props }, icon(name), label)
    bulk.replaceChildren(h('strong', {}, `${picked.size} selected`),
      h('button', { className: 'quiet', onclick: () => { shown.forEach(c => picked.set(idOf(c), c)); draw() } }, `Select all ${shown.length}`),
      act('play', 'Play', () => { view(list.sort((a, b) => a.start - b.start), 0); return false }),
      act('star', un ? 'Star' : 'Remove stars', () => setMark(list, { star: un })),
      act('save', fresh.length ? `Save ${fresh.length}` : 'All saved', async () => { await saveClips(fresh); toast(`Saving ${count(fresh.length, 'clip')} to this computer`) }, { disabled: !fresh.length }),
      full() && act('film', 'Make a film', () => makeFilm(list.sort((a, b) => a.start - b.start).map(c => partOf(c))), { title: 'Joins the clips into one video, in the original quality' }) || '',
      act('bin', 'Delete copies', async () => {
        const only = saved.filter(c => !c.card).length
        if (!await ask(`Move ${count(saved.length, 'copy', 'copies')} on this computer to the recycle bin?` + (only ? ` ${only === 1 ? 'One of them is' : only + ' of them are'} no longer on the memory card.` : ' The clips stay on the memory card.'), 'Delete', true)) return false
        toast(`${count(await dropClips(saved), 'copy', 'copies')} moved to the recycle bin`)
      }, { disabled: !saved.length }),
      iconButton('close', 'Clear the selection', done))
  }

  const play = (c, list) => { const asc = mode === 'search' ? list : [...list].sort((a, b) => a.start - b.start); view(asc, asc.indexOf(c)) }

  function draw() {
    if (s.dead) return
    const y = main.scrollTop, focused = body.contains(document.activeElement)
    check.disabled = app.state.cameras.some(c => clipsOf(c.did).loading)
    if (wanted) openWanted()
    const all = pool(), days = [...new Set(all.map(c => dayOf(c.start)))].sort()
    if (mode === 'days' && !days.includes(day) && days.length) day = day && days.findLast(d => d <= day) || (day ? days[0] : days.at(-1))
    drawSide()
    shown = []
    if (mode === 'search') drawFound(); else if (mode === 'stars') drawStars(); else if (mode === 'events') drawEvents(); else drawDay(all, days)
    // clips that were listed again are other objects by now
    for (const c of shown) if (picked.has(idOf(c))) picked.set(idOf(c), c)
    drawBulk()
    main.scrollTop = y
    if (focused && !body.contains(document.activeElement)) body.focus()
  }
  function openWanted() {
    const { did, t } = wanted, v = clipsOf(did), c = v.list.findLast(c => c.start <= t + 2 && t <= c.start + c.duration + 3)
    if (!c && (!v.ready || v.loading)) return
    wanted = null
    if (c) { day = dayOf(c.start); setTimeout(() => { if (!s.dead) { const list = pool().filter(x => dayOf(x.start) === day).sort((a, b) => a.start - b.start); view(list, list.findIndex(x => idOf(x) === idOf(c))) } }) }
    else toast(Date.now() / 1000 - t < 300 ? 'That clip is not finished yet. Try again in a minute.' : 'There is no clip from that moment.')
  }

  const errors = () => app.state.cameras.filter(c => !off.has(c.did) && !clipsOf(c.did).loading && clipsOf(c.did).error).map(c => h('p', { className: 'banner' }, `${c.name}: showing the last known list. ${cap(clipsOf(c.did).error)}`))
  const cards = (list, full) => h('div', { className: 'cliplist' }, list.map(c => card(c, list, full)))

  function drawDay(all, days) {
    if (!days.length) {
      const busy = app.state.cameras.some(c => clipsOf(c.did).loading), some = everyClip().length
      return body.replaceChildren(...errors(), h('p', { className: 'empty' }, busy ? 'Reading the memory cards…' : some ? 'No clips fit these filters.' : 'No clips on the memory cards yet.'),
        some && !busy ? h('p', { className: 'center' }, h('button', { onclick: () => { kind = ''; off.clear(); draw() } }, 'Clear the filters')) : '')
    }
    const i = days.indexOf(day), list = shown = all.filter(c => dayOf(c.start) === day).sort((a, b) => b.start - a.start)
    const go = n => () => { day = days[n]; month = null; picked.clear(); picking = false; draw(); main.scrollTop = 0 }
    const fresh = list.filter(c => !c.pc), saving = app.state.cameras.filter(c => c.saving)
    // latest first, in four parts of the day
    const parts = Map.groupBy(list, c => Math.floor(new Date(c.start * 1000).getHours() / 6))
    body.replaceChildren(...errors(),
      h('div', { className: 'row' }, iconButton('left', 'Previous day with clips', go(i - 1), { disabled: i === 0 }), iconButton('right', 'Next day with clips', go(i + 1), { disabled: i === days.length - 1 }),
        h('h2', { className: 'day' }, nearDay(day)), h('span', { className: 'dim' }, count(list.length, 'clip')), h('span', { className: 'push' }),
        h('button', { onclick: () => play(list.at(-1), list), title: 'Turn on “Play on” in the player to watch them in a row' }, icon('play'), 'Play from the start'),
        saving.length ? h('button', { onclick: attempt(() => Promise.all(saving.map(c => api('save?' + q(c.did), { cancel: true })))) }, `Cancel saving (${saving.reduce((n, c) => n + c.saving, 0)} left)`)
          : h('button', { disabled: !fresh.length, onclick: attempt(async () => { await saveClips(fresh); toast(`Saving ${count(fresh.length, 'clip')} to this computer`) }) }, icon('save'), fresh.length ? `Save ${fresh.length} to computer` : 'All saved')),
      ribbon(day, ordered().filter(c => !off.has(c.did)).map(c => ({ camera: c, clips: list.filter(x => x.did === c.did) })), c => play(c, list)),
      (together => together.length ? h('section', { className: 'part' }, h('h3', {}, 'Seen by several cameras'), h('div', { className: 'events' }, together.map(eventCard))) : '')(full() ? eventsOf(list).reverse() : []),
      ...[...parts].map(([x, some]) => h('section', { className: 'part' }, h('h3', {}, ['Night', 'Morning', 'Afternoon', 'Evening'][x]), h('div', { className: 'cliplist' }, some.map(c => card(c, list))))))
  }
  // Moments that several cameras filmed.
  function drawEvents() {
    const list = eventsOf(everyClip().filter(c => !off.has(c.did))).filter(e => e.clips.some(fits)).reverse()
    const days = [...Map.groupBy(list.slice(0, many), e => dayOf(e.from))]
    body.replaceChildren(h('div', { className: 'row' }, h('h2', { className: 'day' }, 'Events'), h('span', { className: 'dim' }, count(list.length, 'event')), h('span', { className: 'push' }), h('button', { onclick: () => setMode('days') }, 'Back to days')),
      h('p', { className: 'dim gap' }, 'Something that several cameras filmed within a minute of each other. Open one to watch all of them at the same time.'),
      ...days.map(([d, some]) => h('section', { className: 'part' }, h('h3', {}, nearDay(d)), h('div', { className: 'events' }, some.map(eventCard)))),
      list.length ? '' : h('p', { className: 'empty' }, 'No event was filmed by more than one camera.'),
      list.length > many ? h('p', { className: 'center' }, h('button', { onclick: () => { many += 60; draw() } }, 'Show earlier events')) : '')
  }
  function drawStars() {
    const list = shown = starred()
    body.replaceChildren(h('div', { className: 'row' }, h('h2', { className: 'day' }, 'Starred'), h('span', { className: 'dim' }, count(list.length, 'clip')), h('span', { className: 'push' }), h('button', { onclick: () => setMode('days') }, 'Back to days')),
      list.length ? cards(list, true) : h('p', { className: 'empty' }, 'No starred clips here yet. The star on a clip copies it to this computer and protects it from the clean-up.'))
  }
  function drawFound() {
    const st = app.state.search || {}
    if (!found) { if (!asked) return setMode('days'); return void search(asked) }
    if (found.setup && !st.ready) return body.replaceChildren(searchSetup())
    if (found.setup) return void search(asked)
    shown = found.list
    body.replaceChildren(h('div', { className: 'row' }, h('h2', {}, found.busy ? 'Searching…' : found.error ? cap(found.error) : found.list.length ? `Closest to “${found.text}”` : 'No clips to compare with yet'),
      h('span', { className: 'push' }), h('button', { onclick: () => setMode('days') }, 'Back to days')),
    h('p', { className: 'dim gap' }, 'Best match first. Your words are compared with the preview picture of each clip, so there are always results, even if nothing really fits.' + (st.indexed < st.total ? ` ${st.indexed.toLocaleString()} of ${st.total.toLocaleString()} clips can be searched so far.` : '')),
    cards(found.list, true))
  }

  body.tabIndex = -1
  completeClips()
  draw()
  if (mode === 'search' && asked && !found) search(asked)
  let queued
  const later = () => { if (!queued) queued = requestAnimationFrame(() => { queued = 0; draw() }) } // several cameras answer at once
  for (const e of ['cliplist', 'marked', 'seen', 'sun', 'state', 'order']) s.on(e, later)
  s.on('search', () => { if (found?.setup) draw() })
  s.on('find', text => search(text))
  return s.end
}

// The offer to set up the search, or the progress of doing so.
export function searchSetup() {
  const s = app.state.search || {}
  return h('div', { className: 'offer' }, h('h2', {}, 'Search clips by describing them'),
    h('p', {}, 'Find “a red car” or “a person with a package” among your clips. It works on this computer: neither the pictures nor your searches are sent anywhere.'),
    h('p', { className: 'dim' }, `It needs a one-time download of ${Math.round((s.size || 0) / 1e6)} MB (the SigLIP picture model and Microsoft’s ONNX Runtime). The app then fetches and studies the preview picture of every clip while it runs. The first time that can take an hour or more.`),
    s.error && h('p', { className: 'bad' }, s.error),
    s.old ? [h('p', { role: 'status' }, 'First install the current Microsoft Visual C++ Redistributable. The one on this computer is missing or too old, and the search would crash the app.'),
      h('div', { className: 'row' }, h('button', { className: 'primary', title: 'Opens Microsoft’s download in the browser', onclick: () => window.open('https://aka.ms/vs/17/release/vc_redist.x64.exe', '_blank', 'noopener,noreferrer') }, 'Download from Microsoft'),
        h('button', { onclick: attempt(() => api('search', { on: true })) }, 'I have installed it'))]
    : s.percent >= 0 ? h('p', { role: 'status' }, `Downloading… ${s.percent}%`, h('progress', { max: 100, value: s.percent })) : h('button', { className: 'primary', onclick: attempt(() => api('search', { on: true })) }, 'Download and set up'))
}
