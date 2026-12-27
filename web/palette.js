// Ctrl+K: everything the app can do, found by typing.
import { app, h, icon, keepToast, full } from './util.js'

export function palette(commands) {
  if (document.querySelector('.palette')) return
  const box = h('input', { type: 'text', placeholder: full() ? 'Type a command, a camera, or what a clip shows' : 'Type a command or a camera', ariaLabel: 'Command', role: 'combobox', autocomplete: 'off' })
  const list = h('div', { className: 'hits', role: 'listbox', id: 'hits' })
  const d = h('dialog', { className: 'palette', ariaLabel: 'Commands' }, h('div', { className: 'seek' }, icon('search'), box), list)
  box.setAttribute('aria-controls', 'hits'); box.setAttribute('aria-expanded', 'true')
  let hits = [], at = 0
  const run = x => { d.close(); x.run() }
  function draw() {
    const text = box.value.trim(), parts = text.toLowerCase().split(/\s+/).filter(Boolean)
    hits = commands.filter(c => parts.every(p => (c.name + ' ' + (c.also || '')).toLowerCase().includes(p))).slice(0, 12)
    if (full() && text.length > 1) hits.push({ icon: 'clips', name: `Search clips for “${text}”`, run: () => app.search(text) })
    at = Math.min(at, hits.length - 1)
    list.replaceChildren(...hits.map((c, i) => h('button', { role: 'option', id: 'hit' + i, tabIndex: -1, ariaSelected: String(i === at), onclick: () => run(c), onpointermove: () => { if (at !== i) { at = i; mark() } } }, icon(c.icon), h('span', {}, c.name), c.key ? h('kbd', {}, c.key) : '')))
    mark()
  }
  const mark = () => { [...list.children].forEach((b, i) => { b.ariaSelected = String(i === at) }); box.setAttribute('aria-activedescendant', 'hit' + at); list.children[at]?.scrollIntoView({ block: 'nearest' }) }
  box.oninput = () => { at = 0; draw() }
  box.onkeydown = e => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); at = (at + (e.key === 'ArrowDown' ? 1 : -1) + hits.length) % hits.length; mark() }
    if (e.key === 'Enter' && hits[at]) { e.preventDefault(); run(hits[at]) }
  }
  d.onclick = e => { if (e.target === d) d.close() }
  d.onclose = () => { keepToast(d); d.remove() }
  document.body.append(d)
  draw()
  d.showModal()
}
