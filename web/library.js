// Snapshots and recordings of the live view, and the space everything takes.
import { app, h, api, attempt, scope, camera, clock, dayOf, nearDay, size, count, icon, q, full, brief } from './util.js'
import { view, fileURL } from './viewer.js'

let kind = '', only = ''
export const showFilms = () => { kind = 'film'; only = '' }
const NAMES = { snapshot: 'Snapshot', recording: 'Recording', film: 'Film' }

// How the space on the disk is used, one colour per type.
export function storageBar(s) {
  const sum = f => s.cameras.reduce((n, c) => n + c[f].bytes, 0), files = f => s.cameras.reduce((n, c) => n + c[f].files, 0)
  const parts = [['clips', 'Copied clips', 'c1'], ['recordings', 'Recordings', 'c2'], ['films', 'Films', 'c3'], ['snapshots', 'Snapshots', 'c4']].map(([k, name, cls]) => ({ name, cls, bytes: sum(k), files: files(k) })).filter(p => p.files || p.name !== 'Films' || full())
  const all = parts.reduce((n, p) => n + p.bytes, 0)
  return h('div', { className: 'usage' },
    h('div', { className: 'usage-bar', role: 'img', ariaLabel: parts.map(p => `${p.name} ${size(p.bytes)}`).join(', ') }, parts.filter(p => p.bytes).map(p => h('i', { className: p.cls, title: `${p.name}: ${size(p.bytes)}`, style: `flex:${p.bytes / all}` }))),
    h('ul', {}, parts.map(p => h('li', {}, h('i', { className: 'swatch ' + p.cls }), p.name, h('span', { className: 'dim num' }, ` ${size(p.bytes)}, ${count(p.files, 'file')}`))),
      s.free >= 0 && h('li', { className: 'dim num' }, `${size(s.free)} free on this disk`)))
}

export function libraryView(main) {
  const s = scope()
  let list = null, use = null, error = ''
  const body = h('div'), usage = h('div'), kinds = h('div', { className: 'seg', role: 'group', ariaLabel: 'Type' }), cams = h('select', { ariaLabel: 'Camera', onchange: () => { only = cams.value; draw() } })
  main.replaceChildren(h('header', { className: 'head' }, h('div', {}, h('h1', {}, 'Library'), h('p', { className: 'dim' }, 'What you captured from the live view' + (full() ? ', and films made of clips' : ''))), h('span', { className: 'push' }), kinds, cams,
    h('button', { onclick: attempt(() => api('folder' + (only ? '?' + q(only) : ''), {})) }, icon('folder'), 'Open folder')), usage, body)

  function draw() {
    if (s.dead) return
    if (only && !camera(only)) only = ''
    kinds.replaceChildren(...[['', 'All'], ['snapshot', 'Snapshots'], ['recording', 'Recordings'], ['film', 'Films']].filter(([k]) => k !== 'film' || full() || list?.some(x => x.kind === 'film')).map(([k, t]) => h('button', { ariaPressed: String(k === kind), onclick: () => { kind = k; draw() } }, t)))
    cams.replaceChildren(h('option', { value: '' }, 'All cameras'), ...app.state.cameras.map(c => h('option', { value: c.did, selected: c.did === only }, c.name)))
    cams.hidden = app.state.cameras.length < 2
    usage.replaceChildren(use ? storageBar(use) : '')
    if (!list) return body.replaceChildren(h('p', { className: 'empty' }, error || 'Loading…'))
    const some = list.filter(x => (!kind || x.kind === kind) && (!only || x.did === only)).map(x => ({ ...x, file: true }))
    if (!some.length) return body.replaceChildren(h('div', { className: 'empty' }, h('p', {}, 'Nothing here yet. Take a snapshot or start a recording while you watch a camera live.' + (full() ? ' For a film, select clips under Recordings, or trim one in the player.' : '')), h('p', {}, h('button', { onclick: () => app.go('live') }, 'Go to live view'))))
    const days = Map.groupBy(some, x => dayOf(x.time))
    body.replaceChildren(...[...days].map(([d, xs]) => h('section', { className: 'shelf' }, h('h2', { className: 'day' }, nearDay(d)), h('div', { className: 'cliplist' }, xs.map(x =>
      h('div', { className: 'clip' }, h('button', { className: 'open', ariaLabel: `Open ${x.kind} from ${clock(x.time)}`, onclick: () => view(some, some.indexOf(x), { gone: load }) },
        h('span', { className: 'pic' }, icon({ snapshot: 'snap', recording: 'record', film: 'film' }[x.kind]), x.kind === 'snapshot' ? h('img', { src: fileURL(x), alt: '', loading: 'lazy' }) : h('video', { src: fileURL(x) + '#t=0.5', preload: 'metadata', muted: true })),
        h('span', { className: 'meta' }, h('strong', { className: 'num' }, clock(x.time)), h('span', { className: 'dim' }, NAMES[x.kind])),
        h('span', { className: 'dim cut' }, `${brief(x.did)}, ${size(x.size)}`))))))))
  }
  const load = async () => {
    try { [list, use] = await Promise.all([api('media'), api('storage')]) } catch (e) { error = e.message }
    draw()
  }
  draw()
  load()
  s.on('state', draw)
  s.on('recording', load)
  s.on('film', f => { if (f.finished) load() })
  return s.end
}
