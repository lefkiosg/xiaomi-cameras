// Clips, detections and sunshine of every camera, loaded once and kept current.
import { api, app, camera, emit, h, on, q, icon, full } from './util.js'

const clips = new Map() // did -> { list, error, loading, ready }
const seen = new Map() // did -> detections, oldest first
const sun = new Map() // did -> [from, to] spans in unix time

export const clipsOf = did => clips.get(did) || { list: [], error: '', loading: true, ready: false }
export const detectionsOf = did => seen.get(did)
export const sunOf = did => sun.get(did) || []
export const everyClip = () => app.state.cameras.flatMap(c => clipsOf(c.did).list)

// how: 'cached' reads what the app knows, 'force' asks the memory card in any case.
async function loadClips(did, how = '') {
  let v = clips.get(did)
  if (!v) clips.set(did, v = { list: [], error: '', loading: false, ready: false, full: false, turn: 0 })
  const mine = ++v.turn, card = how !== 'cached'
  const show = r => { v.list = r.clips.map(c => ({ ...c, did })); emit('cliplist', did) }
  if (card) { v.loading = true; emit('cliplist', did) }
  try {
    if (!v.ready || !card) {
      const r = await api('clips?cached=1&' + q(did))
      if (mine !== v.turn) return
      v.ready = true
      show(r)
      // Go on when this cut off a reading of the card, or when nothing is known yet.
      if (!card) return v.loading || !v.full && !v.list.length ? loadClips(did) : undefined
    }
    const r = await api(`clips?${q(did)}${how === 'force' ? '&force=1' : ''}`)
    if (mine !== v.turn) return
    v.error = r.error || ''
    v.loading = false
    v.full = true
    show(r)
  } catch (e) { if (mine === v.turn) { v.error = e.message; v.loading = false; v.full = true; emit('cliplist', did) } }
}
// Recordings need the current list, also of cameras not asked at the start.
export const completeClips = () => app.state.cameras.forEach(c => { if (!clips.get(c.did)?.full && !clips.get(c.did)?.loading) loadClips(c.did) })
async function loadSeen(did) {
  try { seen.set(did, await api('detections?' + q(did))); emit('seen', did) } catch { /* the next event tries again */ }
}
async function loadSun(did) {
  try {
    const v = await api('power?' + q(did)), out = []
    const put = (a, b) => { const last = out.at(-1); if (last && a <= last[1] + 120) last[1] = Math.max(b, last[1]); else out.push([a, b]) }
    if (v.logged) v.solar.forEach(x => { if (x.minutes > 0) put(x.t - 900, x.t) })
    else v.levels.forEach((x, i) => { const next = v.levels[i + 1]; if (x.state === 4 && next && next.t - x.t < 2400) put(x.t, next.t) })
    sun.set(did, out)
    emit('sun', did)
  } catch { /* only decoration */ }
}

export const reloadClips = how => Promise.all(app.state.cameras.map(c => loadClips(c.did, how)))
const known = new Set()
on('state', () => {
  for (const c of app.state.cameras) if (!known.has(c.did)) { known.add(c.did)
    // A base station has mains power. A camera with its own card would have to wake up.
    loadClips(c.did, c.baseName ? '' : 'cached'); loadSeen(c.did); loadSun(c.did) }
  for (const did of known) if (!camera(did)) { known.delete(did); clips.delete(did); seen.delete(did); sun.delete(did) }
})
on('clips', d => loadClips(d.did))
on('detections', d => { loadSeen(d.did); loadClips(d.did, 'cached') })
on('power', () => known.forEach(loadSun))
let soon
on('saved', () => { clearTimeout(soon); soon = setTimeout(() => reloadClips('cached'), 700) })
on('dropped', () => reloadClips('cached'))

/* ---- marks ---- */

export const markOf = c => app.marks[c.did + '/' + c.start] || {}
export async function loadMarks() { app.marks = await api('marks'); emit('marked') }
export async function setMark(list, change) {
  for (const did of new Set(list.map(c => c.did))) await api('mark?' + q(did), { starts: list.filter(c => c.did === did).map(c => c.start), ...change })
  await loadMarks()
}
export async function saveClips(list) {
  for (const did of new Set(list.map(c => c.did))) await api('save?' + q(did), { starts: list.filter(c => c.did === did).map(c => c.start) })
}
export async function dropClips(list) {
  let n = 0
  for (const did of new Set(list.map(c => c.did))) n += (await api('drop?' + q(did), { starts: list.filter(c => c.did === did).map(c => c.start) })).count
  await loadMarks()
  emit('dropped')
  return n
}
// Whether a clip was filmed at an hour when the camera rarely sees such a thing.
export const isOdd = c => full() && (detectionsOf(c.did)?.list || []).some(x => x.u && x.t >= c.start - 2 && x.t <= c.start + c.duration + 3)

/* ---- thumbnails ---- */

// They come from the memory card one at a time, so only those on screen are
// asked for. The latest ones stay in memory, so that redrawing does not flicker.
const urls = new Map(), jobs = []
let active = 0
const io = new IntersectionObserver(es => es.forEach(({ target: img, isIntersecting }) => {
  const i = jobs.indexOf(img)
  if (isIntersecting && i < 0) { jobs.push(img); next() } else if (!isIntersecting && i >= 0) jobs.splice(i, 1)
}), { rootMargin: '200px' })

async function next() {
  if (active >= 2 || !jobs.length) return
  active++
  const img = jobs.shift()
  try {
    if (!urls.has(img.key)) {
      const r = await fetch('/api/thumb?' + img.key)
      if (r.ok) urls.set(img.key, URL.createObjectURL(await r.blob()))
      if (urls.size > 600) { const [k, u] = urls.entries().next().value; URL.revokeObjectURL(u); urls.delete(k) }
    }
    if (urls.has(img.key)) { io.unobserve(img); img.src = urls.get(img.key) } else img.classList.add('none')
  } catch { img.classList.add('none') }
  active--
  next()
}
export function thumb(clip, props = {}) {
  const img = h('img', { alt: '', draggable: false, ...props })
  img.key = `${q(clip.did)}&start=${clip.start}`
  if (urls.has(img.key)) img.src = urls.get(img.key); else io.observe(img)
  return img
}
export const picture = clip => h('span', { className: 'pic' }, icon('clips'), thumb(clip))
