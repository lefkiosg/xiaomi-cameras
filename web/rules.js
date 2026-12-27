// Rules: when a camera sees something, do something.
import { app, h, api, attempt, ask, scope, camera, toast, cap, pad, ago, icon, iconButton, keepToast } from './util.js'
import { KINDS } from './kinds.js'
import { row, toggle } from './controls.js'
import { ordered } from './wall.js'

const time = m => `${pad(m / 60 | 0)}:${pad(m % 60)}`
const list = (words, last = 'or') => words.length < 2 ? words[0] || '' : words.slice(0, -1).join(', ') + ` ${last} ` + words.at(-1)
const nameOf = did => camera(did)?.name || 'a removed camera'
const minutes = n => n === 1 ? '1 minute' : `${n} minutes`

// A rule in words, so that it can be checked by reading it.
export function sentence(r) {
  const what = r.kinds?.length ? 'a ' + list(KINDS.filter(([k]) => r.kinds.includes(k)).map(([, one]) => one.toLowerCase())) : 'anything'
  const where = r.dids?.length ? 'at ' + list(r.dids.map(nameOf)) : 'at any camera'
  const when = r.from === r.to ? '' : ` between ${time(r.from)} and ${time(r.to)}`
  const then = (r.then || []).map(x => {
    const at = x.did ? ` at ${nameOf(x.did)}` : ' there'
    return { light: `switch on the light${at} for ${minutes(x.minutes)}`, record: `record${x.did ? at : ''} for ${minutes(x.minutes)}`, alert: 'send a Windows alert', web: `call ${host(x.url)}` }[x.do]
  })
  return `When ${what} is seen ${where}${when}${r.unusual ? ', at an unusual hour' : ''}: ${list(then, 'and') || 'do nothing yet'}.`
}
const host = u => { try { return new URL(u).host } catch { return 'a web address' } }

const blank = () => ({ id: crypto.randomUUID(), name: '', on: true, dids: [], kinds: ['person'], from: 0, to: 0, unusual: false, then: [] })
const IDEAS = () => [
  app.state.cameras.some(c => c.light) && ['Light at night', 'A person after dark gets light, and you a recording.', { name: 'Light at night', from: 19 * 60, to: 6 * 60 + 30, then: [{ do: 'light', minutes: 3 }, { do: 'record', minutes: 2 }], dids: app.state.cameras.filter(c => c.light).map(c => c.did) }],
  app.state.cameras.length > 1 && ['Follow along', 'One camera sees a person, another one starts to record.', { name: 'Follow along', dids: [ordered()[0].did], then: [{ do: 'record', minutes: 3, did: ordered()[1].did }] }],
  ['Strange hours', 'An alert only for what is unusual at that hour.', { name: 'Strange hours', kinds: [], unusual: true, then: [{ do: 'alert' }] }],
  ['Tell my smart home', 'Calls a web address, for example of Home Assistant.', { name: 'Tell my smart home', then: [{ do: 'web', url: '' }] }],
].filter(Boolean)

let begin = false
export const newRule = () => { begin = true; open?.() }
let open = null

export function rulesView(main) {
  const s = scope()
  let rules = null, last = {}
  const body = h('div', { className: 'rulebook' })
  main.replaceChildren(h('header', { className: 'head' }, h('div', {}, h('h1', {}, 'Rules'), h('p', { className: 'dim' }, 'When a camera sees something, do something')), h('span', { className: 'push' }), h('button', { className: 'primary', onclick: () => edit(blank()) }, icon('add'), 'New rule')), body)
  const save = async next => { await api('rules', next); rules = next; draw() }

  function draw() {
    if (s.dead || !rules) return
    body.replaceChildren(
      rules.length ? h('div', { className: 'panel group' }, rules.map(r => {
        const l = last[r.id]
        return h('div', { className: 'opt' + (r.on ? '' : ' off') }, h('div', { className: 'what' }, h('strong', {}, r.name), h('small', {}, sentence(r)), l && h('small', { className: l.bad ? 'low' : '' }, l.bad ? `Problem ${ago(l.time)}: ${l.text}` : `Last run ${ago(l.time)}: ${cap(l.text)}`)),
          h('div', { className: 'set' }, iconButton('edit', `Edit ${r.name}`, () => edit(r)),
            iconButton('bin', `Delete ${r.name}`, attempt(async () => { if (await ask(`Delete the rule “${r.name}”?`, 'Delete', true)) await save(rules.filter(x => x.id !== r.id)) })),
            toggle(r.on, async (on, box) => { try { await save(rules.map(x => x.id === r.id ? { ...x, on } : x)) } catch (e) { box.checked = !on; toast(cap(e.message)) } }, r.name)))
      })) : '',
      h('h2', {}, rules.length ? 'More ideas' : 'Start with one of these'),
      h('div', { className: 'ideas' }, IDEAS().map(([name, text, r]) => h('button', { onclick: () => edit({ ...blank(), ...structuredClone(r) }) }, h('strong', {}, name), h('span', { className: 'dim' }, text)))),
      h('p', { className: 'dim gap' }, 'Rules run while this app runs, also without a window. They act with a delay, often half a minute or so, because the app learns from Xiaomi’s log what a camera saw. A light that a rule switched on goes off again by itself; one you switched on stays on.'))
  }

  function edit(old) {
    const r = structuredClone(old), isNew = !rules.some(x => x.id === r.id)
    r.dids ||= []; r.kinds ||= []; r.then ||= []
    const err = h('p', { className: 'bad', role: 'alert' }), said = h('p', { className: 'sentence' }), actions = h('div')
    const say = () => { said.textContent = sentence(r) }
    const flip = (key, k) => on => { r[key] = on ? [...r[key], k] : r[key].filter(x => x !== k); say() }
    const name = h('input', { type: 'text', value: r.name, maxLength: 80, placeholder: 'Light at night', ariaLabel: 'Name', oninput: () => { r.name = name.value } })
    const clockBox = (key, label) => h('input', { type: 'time', required: true, value: time(r[key]), ariaLabel: label, onchange: e => { const [a, b] = e.target.value.split(':').map(Number); if (a >= 0) r[key] = a * 60 + b; say() } })
    const hours = h('div', { className: 'set' }), all = r.from === r.to
    const drawHours = always => {
      if (always) r.from = r.to = 0; else if (r.from === r.to) { r.from = 22 * 60; r.to = 6 * 60 }
      hours.replaceChildren(h('select', { ariaLabel: 'When', onchange: e => drawHours(e.target.value === '1') }, h('option', { value: '1', selected: always }, 'All day'), h('option', { value: '0', selected: !always }, 'Between')), ...always ? [] : [clockBox('from', 'From'), 'and', clockBox('to', 'Until')])
      say()
    }
    const where = (x, fits = () => true) => h('select', { ariaLabel: 'Camera', onchange: e => { x.did = e.target.value; say() } }, h('option', { value: '' }, 'that camera'), ordered().filter(fits).map(c => h('option', { value: c.did, selected: c.did === x.did }, c.name)))
    const howLong = x => h('select', { ariaLabel: 'For how long', onchange: e => { x.minutes = +e.target.value; say() } }, [...new Set([1, 2, 3, 5, 10, 15, 30, x.minutes])].sort((a, b) => a - b).map(n => h('option', { value: n, selected: n === x.minutes }, minutes(n))))
    const NAMES = { light: 'Light on', record: 'Record', alert: 'Windows alert', web: 'Call a web address' }
    function drawActions() {
      const free = Object.keys(NAMES).filter(k => (k !== 'alert' || !r.then.some(x => x.do === 'alert')) && (k !== 'light' || app.state.cameras.some(c => c.light)))
      actions.replaceChildren(...r.then.map(x => h('div', { className: 'opt act' }, h('div', { className: 'what' }, NAMES[x.do], x.do === 'web' && h('small', {}, 'Sends the rule, the camera’s name, what was seen and when to this address, as JSON in a POST request.')),
        h('div', { className: 'set' }, x.do === 'light' ? [where(x, c => c.light), howLong(x)] : x.do === 'record' ? [where(x), howLong(x)] : x.do === 'web' ? h('input', { type: 'text', value: x.url || '', placeholder: 'https://', ariaLabel: 'Web address', oninput: e => { x.url = e.target.value.trim(); say() } }) : '',
          iconButton('close', `Remove: ${NAMES[x.do]}`, () => { r.then = r.then.filter(y => y !== x); drawActions() })))),
      h('div', { className: 'row' }, free.map(k => h('button', { onclick: () => { r.then.push({ do: k, ...k === 'light' || k === 'record' ? { minutes: 3 } : {} }); drawActions() } }, icon('add'), NAMES[k]))))
      say()
    }
    const d = h('dialog', { className: 'ask wide editor', ariaLabel: isNew ? 'New rule' : 'Edit rule' }, h('h2', {}, isNew ? 'New rule' : 'Edit rule'),
      row('Name', '', name), h('h3', {}, 'When'),
      row('Is seen', 'Nothing chosen: anything.', KINDS.map(([k, one]) => h('label', { className: 'check' }, toggle(r.kinds.includes(k), flip('kinds', k), one, { className: '' }), one))),
      app.state.cameras.length > 1 && row('At', 'Nothing chosen: any camera.', ordered().map(c => h('label', { className: 'check' }, toggle(r.dids.includes(c.did), flip('dids', c.did), c.name, { className: '' }), c.name))),
      h('div', { className: 'opt' }, h('div', { className: 'what' }, 'Time of day'), hours),
      row('Only at unusual hours', 'The camera saw the same thing around that hour on at most one of the last 28 days.', toggle(r.unusual, on => { r.unusual = on; say() }, 'Only at unusual hours')),
      h('h3', {}, 'Then'), actions, said, err,
      h('div', { className: 'row end' }, h('button', { onclick: () => d.close() }, 'Cancel'), h('button', { className: 'primary', onclick: async () => {
        err.textContent = ''
        try { await save(isNew ? [...rules, r] : rules.map(x => x.id === r.id ? r : x)); d.close(); toast('Rule saved') } catch (e) { err.textContent = cap(e.message) }
      } }, 'Save rule')))
    drawHours(all); drawActions()
    d.onclose = () => { keepToast(d); d.remove() }
    document.body.append(d)
    d.showModal()
    if (!r.name) name.focus()
  }

  const load = attempt(async () => {
    const v = await api('rules')
    rules = v.rules; last = v.last
    draw()
    if (begin) { begin = false; edit(blank()) }
  })
  open = () => { if (rules && begin) { begin = false; edit(blank()) } }
  load()
  s.on('rules', load)
  s.on('state', draw)
  s.add(() => { open = null })
  return s.end
}
