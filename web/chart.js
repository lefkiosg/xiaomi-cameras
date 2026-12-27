// Small SVG charts: one axis, a tooltip on hover or arrow keys.
const NS = 'http://www.w3.org/2000/svg'
const s = (tag, attrs, ...kids) => {
  const el = document.createElementNS(NS, tag)
  for (const k in attrs) el.setAttribute(k, attrs[k])
  el.append(...kids)
  return el
}
const L = 44, R = 8, T = 10, B = 22

function steps(max, whole) {
  const raw = Math.max(max / 3, whole ? 1 : 0), p = 10 ** Math.floor(Math.log10(raw))
  const step = (whole ? [1, 2, 5, 10] : [1, 2, 2.5, 5, 10]).map(x => x * p).find(x => x >= raw)
  const out = []
  for (let v = 0; v < max + step * .999; v += step) out.push(v)
  return out
}

// items: [{ tip, value, parts }] (parts: [{ value, cls }] stack up to value), or for a line { x, value }
// opts: kind 'bars' | 'line', unit(v), ticks [[index or x, text]], min, max, height, pick(item)
export function chart(items, opts) {
  const box = document.createElement('div')
  box.className = 'chart'
  const tip = document.createElement('div')
  tip.className = 'tip'
  tip.hidden = true
  const draw = () => {
    const W = box.clientWidth, H = opts.height || 180
    if (!W) return
    const w = W - L - R, h = H - T - B
    const top = opts.max ?? Math.max(...items.map(i => i.value || 0), opts.floor || 0)
    const ys = opts.ys || steps(top || 1, opts.whole), hi = ys.at(-1), lo = ys[0]
    const y = v => T + h - (v - lo) / (hi - lo) * h
    const line = opts.kind === 'line'
    const x0 = line ? opts.from : 0, x1 = line ? opts.to : items.length
    const x = v => L + (v - x0) / (x1 - x0) * w
    const svg = s('svg', { width: W, height: H, role: 'img', tabindex: 0, 'aria-label': opts.title })
    for (const v of ys) {
      svg.append(s('line', { x1: L, x2: W - R, y1: y(v), y2: y(v), class: v === lo ? 'base' : 'grid' }),
        s('text', { x: L - 8, y: y(v) + 4, 'text-anchor': 'end' }, opts.unit(v)))
    }
    for (const [at, text] of opts.ticks) {
      const px = x(line ? at : at + .5), end = px > W - R - 18
      svg.append(s('text', { x: end ? W - R : px, y: H - 5, 'text-anchor': end ? 'end' : 'middle' }, text))
    }
    const mark = s('g', {})
    if (line) {
      let d = '', prev
      for (const i of items) {
        d += (prev && i.x - prev.x <= opts.gap ? 'L' : 'M') + x(i.x).toFixed(1) + ' ' + y(i.value).toFixed(1)
        const alone = !(prev && i.x - prev.x <= opts.gap)
        if (alone) mark.append(s('circle', { cx: x(i.x), cy: y(i.value), r: 2, class: 'fill' }))
        prev = i
      }
      mark.append(s('path', { d, class: 'line' }))
    } else {
      const slot = w / items.length, bw = Math.max(1, Math.min(24, slot - 2))
      items.forEach((i, n) => {
        if (!i.value) return
        const cx = x(n + .5), stack = (i.parts || [{ value: i.value, cls: '' }]).filter(p => p.value)
        let sum = 0
        stack.forEach((p, k) => {
          const last = k === stack.length - 1, foot = y(sum) - (k && y(sum) - y(sum + p.value) > 3 ? 2 : 0) // a gap between parts
          const t = y(sum += p.value), r = last ? Math.min(4, bw / 2, foot - t) : 0
          mark.append(s('path', { class: 'fill ' + p.cls, d: `M${cx - bw / 2} ${foot}V${t + r}q0 ${-r} ${r} ${-r}h${bw - 2 * r}q${r} 0 ${r} ${r}V${foot}z` }))
        })
      })
    }
    const cursor = s('line', { y1: T, y2: T + h, class: 'cursor', visibility: 'hidden' })
    const dot = s('circle', { r: 4, class: 'dot', visibility: 'hidden' })
    svg.append(cursor, mark, dot)
    let at = -1
    const show = n => {
      at = Math.max(0, Math.min(items.length - 1, n))
      const i = items[at]
      if (!i) return
      const px = x(line ? i.x : at + .5)
      cursor.setAttribute('x1', px); cursor.setAttribute('x2', px); cursor.setAttribute('visibility', 'visible')
      if (line) { dot.setAttribute('cx', px); dot.setAttribute('cy', y(i.value)); dot.setAttribute('visibility', 'visible') }
      tip.replaceChildren(...i.tip.map((t, k) => { const p = document.createElement(k ? 'span' : 'strong'); p.textContent = t; return p }))
      tip.hidden = false
      tip.style.left = Math.max(0, Math.min(W - tip.offsetWidth, px - tip.offsetWidth / 2)) + 'px'
    }
    const hide = () => { tip.hidden = true; cursor.setAttribute('visibility', 'hidden'); dot.setAttribute('visibility', 'hidden') }
    const near = e => {
      const px = (e.clientX - svg.getBoundingClientRect().left - L) / w * (x1 - x0) + x0
      if (!line) return Math.floor(px)
      let best = 0
      items.forEach((i, n) => { if (Math.abs(i.x - px) < Math.abs(items[best].x - px)) best = n })
      return best
    }
    svg.onpointermove = e => show(near(e))
    svg.onpointerleave = svg.onblur = hide
    svg.onkeydown = e => {
      if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') { e.preventDefault(); show(at < 0 ? items.length - 1 : at + (e.key === 'ArrowRight' ? 1 : -1)) }
      if (e.key === 'Enter' && at >= 0) opts.pick?.(items[at])
    }
    if (opts.pick) { svg.style.cursor = 'pointer'; svg.onclick = e => { const i = items[near(e)]; if (i) opts.pick(i) } }
    box.replaceChildren(svg, tip)
  }
  const ro = new ResizeObserver(draw)
  ro.observe(box)
  return box
}
