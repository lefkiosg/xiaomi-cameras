// Settings of a camera, as listed by the server.
import { api, ask, h, q, toast, cap } from './util.js'

export const row = (label, hint, ...set) => h('div', { className: 'opt' }, h('div', { className: 'what' }, label, hint && h('small', {}, hint)), h('div', { className: 'set' }, set))
export const toggle = (value, f, label, props = {}) => h('input', { type: 'checkbox', className: 'switch', checked: !!value, ariaLabel: label, onchange: e => f(e.target.checked, e.target), ...props })

export function drawControls(c, cs, { flat } = {}) {
  if (!cs.length) return [h('p', { className: 'opt dim' }, 'No settings are available for this model.')]
  const set = async (x, value) => {
    try { await api('controls?' + q(c.did), { key: x.key, value }); x.value = value; toast(`${x.label}: changed`); return true } catch (e) { toast(cap(e.message)); return false }
  }
  const out = []
  for (const g of new Set(cs.map(x => flat ? '' : x.group))) {
    if (g) out.push(h('h3', { className: 'opt' }, g))
    for (const x of cs.filter(x => flat || x.group === g)) {
      let el
      if (x.kind === 'switch') {
        el = toggle(x.value === true, async (on, box) => {
          const loud = x.confirm && on === (x.key !== 'power')
          if (loud && !await ask(x.confirm)) { box.checked = !on; return }
          box.disabled = true
          if (!await set(x, on)) box.checked = !on
          box.disabled = false
        }, x.label)
      } else if (x.kind === 'choice') {
        el = h('select', { ariaLabel: x.label, onchange: async () => { if (!await set(x, +el.value)) el.value = x.value } },
          x.options.map(o => h('option', { value: o.value }, o.label)))
        el.value = x.value
      } else {
        const text = h('span', { className: 'num' }, x.value + (x.unit || ''))
        const r = h('input', { type: 'range', min: x.min || 0, max: x.max, ariaLabel: x.label })
        r.value = x.value
        r.oninput = () => { text.textContent = r.value + (x.unit || '') }
        r.onchange = async () => { if (!await set(x, +r.value)) { r.value = x.value; r.oninput() } }
        el = [text, r]
      }
      out.push(row(x.label, flat ? '' : x.hint, el))
    }
  }
  return out
}
