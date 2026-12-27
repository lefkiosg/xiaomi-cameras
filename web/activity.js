// What the cameras recognised: per day, by hour, by weekday, and at odd times.
import { app, h, scope, camera, fullDay, shortDay, dayOf, keyOf, noon, hm, pad, icon, saveCSV, count } from './util.js'
import { chart } from './chart.js'
import { KINDS, kindName } from './kinds.js'
import { detectionsOf } from './data.js'
import { showClip } from './clips.js'

let range = 30, only = '', listed = 10

export function activityView(main) {
  const s = scope()
  let day = '', opened = false
  const body = h('div', { className: 'charts' })
  const ranges = h('div', { className: 'seg', role: 'group', ariaLabel: 'Period' })
  const cams = h('div', { className: 'seg', role: 'group', ariaLabel: 'Camera' })
  const csv = h('button', { title: 'Save the detections of this period as a table' }, icon('save'), 'Export')
  main.replaceChildren(h('header', { className: 'head' }, h('div', {}, h('h1', {}, 'Activity')), h('span', { className: 'push' }), cams, ranges, csv), body)
  const pick = (label, on, f) => h('button', { ariaPressed: String(on), onclick: () => { f(); draw() } }, label)

  function draw() {
    if (s.dead) return
    if (!camera(only)) only = ''
    cams.replaceChildren(pick('All cameras', !only, () => { only = '' }), ...app.state.cameras.map(c => pick(c.name, only === c.did, () => { only = c.did })))
    cams.hidden = app.state.cameras.length < 2
    ranges.replaceChildren(...[[7, '7 days'], [30, '30 days'], [90, '90 days'], [0, 'All']].map(([n, t]) => pick(t, n === range, () => { range = n; day = '' })))
    const shown = app.state.cameras.filter(c => !only || c.did === only)
    csv.disabled = true
    if (!shown.every(c => detectionsOf(c.did))) return body.replaceChildren(h('p', { className: 'empty' }, 'Loading…'))
    const all = shown.flatMap(c => detectionsOf(c.did).list.map(x => ({ ...x, c, d: dayOf(x.t) }))).sort((a, b) => a.t - b.t)
    const failed = shown.map(c => detectionsOf(c.did).error).find(Boolean)
    if (!all.length) return body.replaceChildren(h('p', { className: 'empty' }, failed ? 'Xiaomi’s detection log could not be read: ' + failed : 'Nothing detected yet. This needs motion detection to be on in the camera settings.'))

    const today = new Date(); today.setHours(12, 0, 0, 0)
    const back = i => { const d = new Date(today); d.setDate(d.getDate() - i); return keyOf(d) }
    const known = Math.round((today - noon(all[0].d)) / 864e5) + 1
    const n = range ? Math.min(range, Math.max(known, 7)) : Math.max(known, 7)
    const days = Array.from({ length: n }, (_, i) => back(n - 1 - i))
    const list = all.filter(x => x.d >= days[0])
    // The same number of days before, if all of them are known.
    const earlier = known >= 2 * n ? all.filter(x => x.d < days[0] && x.d >= back(2 * n - 1)) : null
    const kinds = KINDS.filter(([k]) => all.some(x => x.k === k))
    const tally = items => Object.fromEntries(kinds.map(([k]) => [k, items.filter(x => x.k === k).length]))
    const parts = t => kinds.map(([k]) => ({ value: t[k], cls: 'k-' + k }))
    const sum = t => Object.values(t).reduce((a, b) => a + b, 0)
    const lines = t => sum(t) ? kinds.filter(([k]) => t[k]).map(([k, one, many]) => count(t[k], one.toLowerCase(), many.toLowerCase())) : ['Nothing detected']
    csv.disabled = false
    csv.onclick = () => saveCSV(`detections ${days[0]} to ${days.at(-1)}.csv`, [['Date', 'Time', 'Camera', 'Recognised', 'Unusual hour'], ...list.map(x => [x.d, hm(x.t), x.c.name, kindName(x.k), x.u ? 'yes' : ''])])

    const byDay = new Map(days.map(d => [d, []]))
    for (const x of list) byDay.get(x.d)?.push(x)
    const perDay = days.map(d => ({ day: d, t: tally(byDay.get(d)) }))
    const stats = h('div', { className: 'stats' }, kinds.map(([k, , many]) => {
      const c = list.filter(x => x.k === k).length, was = earlier?.filter(x => x.k === k).length
      return h('div', { className: 'stat' }, h('span', {}, h('i', { className: 'swatch k-' + k }), many), h('strong', {}, c.toLocaleString()),
        h('small', {}, `${(c / Math.min(n, known)).toFixed(1)} a day`), was != null && h('small', {}, c === was ? `As many as the ${n} days before` : `${Math.abs(c - was)} ${c > was ? 'more' : 'fewer'} than the ${n} days before`))
    }))
    const step = Math.max(1, Math.ceil(n / 7))
    const bars = chart(perDay.map(x => ({ day: x.day, value: sum(x.t), parts: parts(x.t), tip: [fullDay(x.day), ...lines(x.t)] })), {
      title: 'Detections per day', floor: 3, whole: true, unit: v => v.toLocaleString(),
      ticks: days.map((d, i) => [i, shortDay(d)]).filter(([i]) => (n - 1 - i) % step === 0),
      pick: i => { day = day === i.day ? '' : i.day; draw() },
    })
    const base = day ? byDay.get(day) || [] : list
    const hours = Array.from({ length: 24 }, (_, i) => tally(base.filter(x => new Date(x.t * 1000).getHours() === i)))
    const clockChart = chart(hours.map((t, i) => ({ value: sum(t), parts: parts(t), tip: [`${pad(i)}:00 to ${pad((i + 1) % 24)}:00`, ...lines(t)] })), {
      title: 'Detections by time of day', floor: 3, whole: true, unit: v => v.toLocaleString(), ticks: [0, 3, 6, 9, 12, 15, 18, 21].map(i => [i, pad(i) + ':00']),
    })

    const odd = list.filter(x => x.u).toReversed()
    const table = h('details', { open: opened }, h('summary', {}, 'Show as table'), h('div', { className: 'scroll' }, h('table', {},
      h('thead', {}, h('tr', {}, ['Day', ...kinds.map(k => k[2])].map(t => h('th', {}, t)))),
      h('tbody', {}, perDay.toReversed().map(x => h('tr', {}, [fullDay(x.day), ...kinds.map(([k]) => x.t[k])].map(t => h('td', {}, t))))))))
    table.ontoggle = () => { opened = table.open }

    const y = main.scrollTop
    body.replaceChildren(failed ? h('p', { className: 'banner' }, 'The last update failed: ' + failed) : '', stats,
      h('section', { className: 'panel wide' }, h('h2', {}, 'Per day'), h('p', { className: 'dim' }, 'Select a day to see its hours.'), bars, table),
      h('section', { className: 'panel' }, h('div', { className: 'row' }, h('h2', {}, day ? `By time of day on ${fullDay(day)}` : `By time of day, ${n} days together`), day && h('button', { className: 'quiet', onclick: () => { day = ''; draw() } }, 'Show all days')), clockChart),
      n >= 14 ? h('section', { className: 'panel' }, h('h2', {}, 'By weekday and hour'), week(list, days)) : '',
      h('section', { className: 'panel wide' }, h('h2', {}, 'Unusual hours'),
        h('p', { className: 'dim' }, 'Detections at an hour when the camera had seen the same thing on at most one of the 28 days before.'),
        odd.length ? h('ul', { className: 'odd' }, odd.slice(0, listed).map(x => h('li', {}, h('button', { className: 'quiet', onclick: () => { showClip(x.c.did, x.t); app.go('clips') } },
          h('i', { className: 'swatch k-' + x.k }), h('strong', {}, kindName(x.k)), h('span', { className: 'num' }, `${fullDay(x.d)}, ${hm(x.t)}`), h('span', { className: 'dim' }, x.c.name))))) : h('p', {}, known < 15 ? 'This needs 14 days of history.' : 'None in this period.'),
        odd.length > listed && h('button', { onclick: () => { listed += 20; draw() } }, `Show more (${odd.length - listed})`)))
    main.scrollTop = y
  }

  // One cell per weekday and hour, darker to brighter with the daily average.
  function week(list, days) {
    const first = new Intl.Locale(navigator.language).getWeekInfo?.().firstDay ?? 1
    const order = Array.from({ length: 7 }, (_, i) => (first + i) % 7), n = Array(7).fill(0), sums = Array.from({ length: 7 }, () => Array(24).fill(0))
    for (const d of days) n[noon(d).getDay()]++
    for (const x of list) { const t = new Date(x.t * 1000); sums[t.getDay()][t.getHours()]++ }
    const name = (w, long) => new Date(2024, 0, 7 + w, 12).toLocaleDateString([], { weekday: long ? 'long' : 'short' })
    const avg = (w, x) => sums[w][x] / (n[w] || 1), most = Math.max(.01, ...order.flatMap(w => sums[w].map((_, x) => avg(w, x))))
    const said = h('p', { className: 'dim num', role: 'status' }, `Brightest: ${most.toFixed(1)} detections an hour on average`), rest = said.textContent
    const cells = h('div', { className: 'week' }, order.map(w => [h('span', {}, name(w)), sums[w].map((_, x) => {
      const v = avg(w, x)
      const c = h('i', { style: v ? `--v:${Math.round(18 + 82 * v / most)}%` : '--v:0%' })
      c.onpointerenter = () => { said.textContent = `${name(w, true)}, ${pad(x)}:00 to ${pad((x + 1) % 24)}:00: ${v.toFixed(1)} on average, ${sums[w][x]} in all` }
      return c
    })]), h('span'), Array.from({ length: 24 }, (_, x) => h('b', {}, x % 3 ? '' : pad(x))))
    cells.onpointerleave = () => { said.textContent = rest }
    const busiest = order.map(w => sums[w].map((v, x) => [avg(w, x), w, x])).flat().sort((a, b) => b[0] - a[0])[0]
    cells.role = 'img'
    cells.ariaLabel = `Detections by weekday and hour. Busiest: ${name(busiest[1], true)} at ${pad(busiest[2])}:00`
    return [cells, said]
  }
  draw()
  s.on('seen', draw)
  let shown = app.state.cameras.length
  s.on('state', () => { if (app.state.cameras.length !== shown) { shown = app.state.cameras.length; draw() } })
  return s.end
}
