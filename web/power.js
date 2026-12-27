import { app, h, api, q, attempt, toast, scope, savePrefs, saveCSV, icon, pad, keyOf as key, noon, shortDay as short, fullDay as full, hm } from './util.js'
import { chart } from './chart.js'

const DAY = 86400
const time = m => m < 60 ? `${Math.round(m)} min` : `${Math.floor(m / 60)} h ${pad(Math.round(m % 60))} min`
const wh = v => v.toFixed(2) + ' Wh'
const mean = a => a.reduce((x, y) => x + y, 0) / a.length

let range = 30
export const showCamera = did => { wanted = did }
let wanted = ''

export function powerView(main) {
  const s = scope(), cameras = () => app.state.cameras, prefs = () => app.state.prefs
  const data = new Map(), picked = new Map()
  const body = h('div', { className: 'charts power' })
  const ranges = h('div', { className: 'seg', role: 'group', ariaLabel: 'Period' })
  const background = h('div')
  main.replaceChildren(h('header', { className: 'head' }, h('div', {}, h('h1', {}, 'Battery and solar')), h('span', { className: 'push' }), ranges), background, body)

  const drawRanges = () => ranges.replaceChildren(...[[7, '7 days'], [30, '30 days'], [90, '90 days'], [0, 'All']].map(([n, t]) =>
    h('button', { ariaPressed: String(n === range), onclick: () => { range = n; drawRanges(); draw() } }, t)))

  function drawBackground() {
    background.replaceChildren(prefs().collect ? '' : h('div', { className: 'banner' },
      h('p', {}, 'The BW400 Pro keeps no battery history of its own, so it only gets one while this app is running.'),
      h('button', { onclick: attempt(async () => {
        await savePrefs({ collect: true, autostart: true })
        toast('The app now starts with Windows and keeps reading the batteries')
        drawBackground()
      }) }, 'Keep reading in the background')))
  }

  function daysIn(v) {
    const by = new Map(v.days.map(d => [d.day, d]))
    const today = new Date(); today.setHours(12, 0, 0, 0)
    const first = v.days[0] ? noon(v.days[0].day) : today
    const n = range || Math.max(7, Math.round((today - first) / 864e5) + 1)
    return Array.from({ length: n }, (_, i) => {
      const d = new Date(today); d.setDate(d.getDate() - (n - 1 - i))
      return by.get(key(d)) || { day: key(d), missing: true, wh: 0, minutes: 0, low: -1, high: -1, covered: 0 }
    })
  }
  const spread = (list, most) => {
    const step = Math.max(1, Math.ceil(list.length / most))
    return list.map((d, i) => [i, short(d.day)]).filter(([i]) => (list.length - 1 - i) % step === 0)
  }
  const stat = (label, value, note) => h('div', { className: 'stat' }, h('span', {}, label), h('strong', {}, value), note && h('small', {}, note))

  function section(c) {
    const v = data.get(c.did)
    if (!v) return h('section', {}, h('h2', {}, c.name), h('p', { className: 'dim' }, 'Loading…'))
    const days = daysIn(v), logged = v.logged
    const val = d => logged ? d.wh : d.minutes / 60
    const show = d => logged ? wh(d.wh) : time(d.minutes)
    // Days on which a BW400 Pro was hardly watched say nothing about the sun.
    const known = days.filter(d => !d.missing && (logged || d.covered >= 600) && d.day !== key(new Date()))
    const today = v.days.find(d => d.day === key(new Date()))
    const best = known.reduce((a, d) => !a || val(d) > val(a) ? d : a, null)
    const state = { 1: 'charging by cable', 4: 'solar charging' }[v.now?.state] || 'not charging'
    const stats = h('div', { className: 'stats' },
      stat('Battery', v.now ? v.now.level + '%' : 'Unknown', v.now && `${state}, ${hm(v.now.t)}${v.volts ? `, ${v.volts.toFixed(2)} V at last charge` : ''}`),
      (logged || today?.covered >= 30) && stat('Sun today', today ? show(today) : 'Nothing yet', today && (logged ? `${time(today.minutes)} of charging` : `watched for ${time(today.covered)}`)),
      known.length > 0 && stat('Average day', show({ wh: mean(known.map(d => d.wh)), minutes: mean(known.map(d => d.minutes)) }), `over ${known.length} day${known.length === 1 ? '' : 's'}`),
      best && val(best) > 0 && stat('Best day', show(best), short(best.day)),
      v.drain > 0 && stat('Use without sun', `${v.drain}% a day`, v.now && `about ${Math.round(v.now.level / v.drain)} days left without charging`))

    const bars = chart(days.map(d => ({
      day: d.day, value: val(d),
      tip: [full(d.day), ...(d.missing ? [logged ? 'No solar charging logged' : 'No readings'] : [show(d), logged ? `${time(d.minutes)} of charging, ${d.mah} mAh` : `watched for ${time(d.covered)}`, d.low >= 0 && (d.low === d.high ? `Battery ${d.high}%` : `Battery ${d.low} to ${d.high}%`)])].filter(Boolean),
    })), {
      title: `Solar charging per day, ${c.name}`, floor: logged ? .5 : 1, ticks: spread(days, 7),
      unit: x => logged ? +x.toFixed(2) + ' Wh' : +x.toFixed(1) + ' h',
      pick: i => { picked.set(c.did, i.day); draw() },
    })

    const day = picked.get(c.did) || v.days.at(-1)?.day || key(new Date())
    const start = new Date(day + 'T00:00') / 1000
    const inDay = t => t >= start && t < start + DAY
    const hours = [0, 6, 12, 18, 24].map(x => [start + x * 3600, pad(x) + ':00'])
    let detail
    if (logged) {
      // Average power in each quarter hour the camera reported.
      const slots = Array.from({ length: 96 }, (_, i) => ({ value: 0, tip: [`${pad(i >> 2)}:${pad(i % 4 * 15)}`, 'No charging'] }))
      for (const x of v.solar.filter(x => inDay(x.t))) {
        const s = slots[Math.max(0, Math.min(95, Math.floor((x.t - start - 60) / 900)))]
        s.value += x.mv * x.mah / 1e6 * 4
        s.tip = [s.tip[0], `${s.value.toFixed(2)} W average`, `${x.minutes} of 15 min charging`, `Battery ${x.level}%, ${(x.mv / 1000).toFixed(2)} V`]
      }
      detail = chart(slots, { title: `Solar power on ${day}, ${c.name}`, height: 150, floor: .4, ticks: [0, 24, 48, 72].map(i => [i, pad(i / 4) + ':00']), unit: x => +x.toFixed(2) + ' W' })
    }
    const from = new Date(days[0].day + 'T00:00') / 1000
    const levels = (logged ? [...v.levels, ...v.solar] : v.levels).filter(x => x.t >= from).sort((a, b) => a.t - b.t)
    const lineDays = days.length <= 7 ? days.slice(1) : days
    const every = Math.max(1, Math.ceil(lineDays.length / 7))
    const some = logged || days.some(d => d.covered >= 60)
    const line = some && levels.length > 1 && chart(levels.map(x => ({ x: x.t, value: x.level, tip: [`${x.level}%`, `${short(key(new Date(x.t * 1000)))}, ${hm(x.t)}`] })), {
      kind: 'line', title: `Battery level, ${c.name}`, height: 140, from, to: Date.now() / 1000, gap: logged ? 3 * DAY : 3 * 3600, ys: [0, 50, 100],
      ticks: lineDays.map((d, i) => [new Date(d.day + 'T00:00') / 1000, short(d.day), i]).filter(([, , i]) => i % every === 0).map(([a, b]) => [a, b]).filter(([a]) => a > from + (Date.now() / 1000 - from) * .03 && a < from + (Date.now() / 1000 - from) * .97), unit: x => x + '%',
    })

    const table = h('details', {}, h('summary', {}, 'Show as table'), h('div', { className: 'scroll' }, h('table', {},
      h('thead', {}, h('tr', {}, ['Day', logged && 'Energy', 'Solar charging', logged ? 'Charge' : 'Watched', 'Battery'].filter(Boolean).map(t => h('th', {}, t)))),
      h('tbody', {}, days.filter(d => !d.missing).toReversed().map(d => h('tr', {}, [full(d.day), logged && wh(d.wh), time(d.minutes), logged ? d.mah + ' mAh' : time(d.covered), d.low < 0 ? '' : d.low === d.high ? d.high + '%' : `${d.low} to ${d.high}%`].filter(x => x !== false).map(t => h('td', {}, t))))))))
    const open = opened.has(c.did)
    table.open = open
    table.ontoggle = () => table.open ? opened.add(c.did) : opened.delete(c.did)

    const save = h('button', { className: 'quiet', title: 'Save the days of this period as a table', onclick: () => saveCSV(`battery ${c.name.replace(/[^\p{L}\p{N} ._-]/gu, '_')}.csv`, logged
      ? [['Day', 'Energy (Wh)', 'Solar charging (min)', 'Charge (mAh)', 'Lowest %', 'Highest %'], ...days.filter(d => !d.missing).map(d => [d.day, d.wh, d.minutes, d.mah, d.low, d.high])]
      : [['Day', 'Solar charging (min)', 'Watched (min)', 'Lowest %', 'Highest %'], ...days.filter(d => !d.missing).map(d => [d.day, d.minutes, d.covered, d.low, d.high])]) }, icon('save'), 'Export')
    return h('section', { id: 'cam-' + c.did, className: 'panel wide' }, h('div', { className: 'row' }, h('h2', {}, c.name), h('span', { className: 'push' }), some && save),
      v.error && h('p', { className: 'bad' }, 'The last reading failed: ' + v.error),
      stats,
      some && [h('h3', {}, logged ? 'Solar energy per day' : 'Solar charging time per day'),
        logged && h('p', { className: 'dim' }, 'What the battery took in. A full battery takes less, even in bright sun. Select a day to see its hours.'), bars],
      detail && [h('h3', {}, `Solar power on ${full(day)}`), detail],
      h('h3', {}, 'Battery level'), line || h('p', { className: 'dim' }, 'History starts now. The app takes a reading every 15 minutes while it runs.'),
      some && table)
  }
  const opened = new Set()

  const draw = () => { if (!s.dead) { const y = main.scrollTop; body.replaceChildren(...cameras().map(section)); main.scrollTop = y } }
  const load = async () => {
    await Promise.all(cameras().map(async c => { data.set(c.did, await api('power?' + q(c.did))) }))
    draw()
    if (wanted) document.getElementById('cam-' + wanted)?.scrollIntoView()
    wanted = ''
  }
  drawRanges(); drawBackground(); draw()
  attempt(load)()
  s.on('power', attempt(load))
  let shown = cameras().length
  s.on('state', () => { if (cameras().length !== shown) { shown = cameras().length; attempt(load)() } })
  return s.end
}
