// Plays one live camera: fragmented MP4 over a WebSocket into Media Source.
const KEEP = 60 // seconds of video kept, to look back at

export class LivePlayer {
  constructor(video, did, on) {
    Object.assign(this, { video, did, on, queue: [], quality: 0, behind: false, bytes: 0 })
    this.connect()
    this.timer = setInterval(() => this.follow(), 500)
  }

  connect() {
    if (this.closed) return
    this.on.state('connecting')
    const ws = this.ws = new WebSocket(`ws://${location.host}/api/live?did=${encodeURIComponent(this.did)}`)
    ws.binaryType = 'arraybuffer'
    ws.onopen = () => { if (this.quality) this.send({ quality: this.quality }) }
    ws.onmessage = e => typeof e.data === 'string' ? this.message(JSON.parse(e.data)) : this.append(e.data)
    ws.onclose = () => {
      this.stopTalk()
      if (!this.closed) { this.on.state('connecting'); this.retry = setTimeout(() => this.connect(), 2000) }
    }
  }

  send(v) { if (this.ws.readyState === 1) this.ws.send(JSON.stringify(v)) }
  setQuality(q) { this.quality = q; this.send({ quality: q }) }

  message(m) {
    if (m.mime) return this.open(m.mime)
    if ('talk' in m) {
      if (!m.talk) this.stopTalk()
      this.on.talk(m.talk && !!this.mic, m.error)
    }
    if (m.state) this.on.state(m.state)
  }

  open(mime) {
    this.queue = []
    this.behind = false
    this.sb = null
    if (this.unsupported = !MediaSource.isTypeSupported(mime)) {
      this.on.state('error: ' + (mime.includes('hvc1')
        ? 'this browser cannot play H.265 video. Google Chrome with hardware acceleration can'
        : 'this browser cannot play the video format ' + mime))
      return
    }
    const ms = this.ms = new MediaSource()
    if (this.url) URL.revokeObjectURL(this.url)
    this.video.src = this.url = URL.createObjectURL(ms)
    ms.addEventListener('sourceopen', () => {
      if (this.ms !== ms || ms.readyState !== 'open') return
      this.sb = ms.addSourceBuffer(mime)
      this.sb.addEventListener('updateend', () => this.pump())
      this.pump()
    }, { once: true })
    this.video.play().catch(() => {})
  }

  append(b) {
    this.bytes += b.byteLength
    if (this.unsupported) return
    this.queue.push(b)
    this.pump()
  }

  pump() {
    const { sb, video } = this
    if (!sb || sb.updating || !this.queue.length || this.ms.readyState !== 'open') return
    try {
      const b = sb.buffered
      if (b.length && b.end(b.length - 1) - b.start(0) > KEEP * 1.5) {
        const from = b.end(b.length - 1) - KEEP
        if (video.currentTime < from + 1) video.currentTime = from + 1 // looked back for too long
        return sb.remove(0, from)
      }
      const parts = this.queue
      this.queue = []
      sb.appendBuffer(parts.length === 1 ? parts[0] : join(parts))
    } catch (e) {
      console.warn('live', e)
      this.ws.close() // start over
    }
  }

  // Stay close to the live edge without visible jumps.
  follow() {
    const v = this.video, b = v.buffered
    if (v.error) { this.ws.close(); return }
    if (!b.length) return
    const end = b.end(b.length - 1), lag = end - v.currentTime
    if (this.behind) {
      // Old video is dropped in whole groups of pictures, maybe including this one.
      if (v.currentTime < b.start(b.length - 1)) v.currentTime = b.start(b.length - 1) + .1
      v.playbackRate = 1
      if (v.paused) v.play().catch(() => {})
      if (lag < 1.5) this.behind = false
      return
    }
    if (lag > 4 || v.currentTime < b.start(b.length - 1)) v.currentTime = Math.max(b.start(b.length - 1), end - 0.6)
    v.playbackRate = lag > 1.5 ? 1.15 : 1
    if (v.paused && !v.ended) v.play().catch(() => {})
  }

  // Looks back while the stream goes on in the background.
  back(seconds) {
    const v = this.video, b = v.buffered
    if (!b.length) return
    this.behind = true
    v.currentTime = Math.max(b.start(b.length - 1) + .1, v.currentTime - seconds)
  }
  toLive() { this.behind = false; this.follow() }
  get lag() { const b = this.video.buffered; return b.length ? b.end(b.length - 1) - this.video.currentTime : 0 }

  async startTalk() {
    const stream = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true } })
    const ctx = new AudioContext({ sampleRate: 8000 })
    await ctx.audioWorklet.addModule('mic.js')
    const node = new AudioWorkletNode(ctx, 'mic', { numberOfOutputs: 0, channelCount: 1, channelCountMode: 'explicit' })
    node.port.onmessage = e => { if (this.ws.readyState === 1) this.ws.send(e.data) }
    ctx.createMediaStreamSource(stream).connect(node)
    this.mic = { stream, ctx }
    this.send({ talk: true })
  }

  stopTalk() {
    if (!this.mic) return
    this.mic.stream.getTracks().forEach(t => t.stop())
    this.mic.ctx.close()
    this.mic = null
    this.send({ talk: false })
  }

  close() {
    this.closed = true
    this.stopTalk()
    clearInterval(this.timer)
    clearTimeout(this.retry)
    this.ws.close()
    this.video.removeAttribute('src')
    this.video.load()
    if (this.url) URL.revokeObjectURL(this.url)
  }
}

function join(parts) {
  const out = new Uint8Array(parts.reduce((n, p) => n + p.byteLength, 0))
  let at = 0
  for (const p of parts) { out.set(new Uint8Array(p), at); at += p.byteLength }
  return out
}
