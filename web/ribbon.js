// The day ribbon: a day from midnight to midnight, one lane per camera. Light
// ground is time when the sun charged that camera, coloured ticks are clips.
import { h, clock, midnight, pad, dayOf, brief } from './util.js'
import { kindName } from './kinds.js'
import { sunOf, thumb } from './data.js'

export function ribbon(day, lanes, open) {
  const zero = midnight(day), end = midnight(dayOf(zero + 36 * 3600)), span = end - zero
  const at = t => Math.max(0, Math.min(100, (t - zero) / span * 100))
  const tip = h('div', { className: 'peek', hidden: true })
  let shown = null
  const near = (e, clips) => {
    const r = e.currentTarget.getBoundingClientRect(), t = zero + (e.clientX - r.left) / r.width * span
    let best = null, gap = span / r.width * 9 // pixels
    for (const c of clips) { const d = t < c.start ? c.start - t : Math.max(0, t - c.start - c.duration); if (d < gap) { best = c; gap = d } }
    return best
  }
  const hide = () => { tip.hidden = true; shown = null }
  const rows = lanes.map(({ camera, clips }) => {
    const track = h('div', { className: 'track' },
      sunOf(camera.did).filter(([a, b]) => b > zero && a < end).map(([a, b]) => h('span', { className: 'sun', style: `left:${at(a)}%;width:${at(b) - at(a)}%` })),
      clips.map(c => h('i', { className: c.kinds.length ? 'k-' + c.kinds[0] : '', style: `left:${at(c.start)}%;width:${c.duration / span * 100}%` })))
    if (day === dayOf(Date.now() / 1000)) track.append(h('span', { className: 'now', style: `left:${at(Date.now() / 1000)}%` }))
    track.onpointermove = e => {
      const c = near(e, clips)
      track.style.cursor = c ? 'pointer' : ''
      if (!c) return hide()
      if (c !== shown) {
        shown = c
        tip.replaceChildren(h('span', { className: 'pic' }, thumb(c)), h('strong', {}, clock(c.start)), h('span', {}, c.kinds.map(kindName).join(', ') || 'Not labelled'))
        tip.hidden = false
      }
      const box = track.closest('.ribbon').getBoundingClientRect()
      tip.style.left = Math.max(0, Math.min(box.width - 180, e.clientX - box.left - 90)) + 'px'
      tip.style.top = track.getBoundingClientRect().bottom - box.top + 8 + 'px'
    }
    track.onpointerleave = hide
    track.onclick = e => { const c = near(e, clips); if (c) { hide(); open(c) } }
    return h('div', { className: 'lane' }, h('span', { className: 'cut', title: camera.name }, brief(camera.did)), track)
  })
  return h('div', { className: 'ribbon', ariaHidden: 'true' }, rows,
    h('div', { className: 'lane hours' }, h('span'), h('div', {}, [0, 3, 6, 9, 12, 15, 18, 21, 24].map(x => h('b', { style: `left:${x / 24 * 100}%` }, pad(x % 24))))),
    lanes.some(l => sunOf(l.camera.did).some(([a, b]) => b > zero && a < end)) ? h('p', { className: 'legend' }, h('i'), 'The sun charged the camera') : '', tip)
}
