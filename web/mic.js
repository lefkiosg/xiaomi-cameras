// Turns 8 kHz microphone samples into 40 ms packets of G.711 A-law.
const alaw = v => {
  let s = Math.max(-32768, Math.min(32767, Math.round(v * 32767)))
  const sign = s >= 0 ? 0x80 : 0
  if (s < 0) s = -s - 1
  s >>= 3 // 13 bits
  let exp = 0
  for (let x = s >> 5; x > 0 && exp < 7; x >>= 1) exp++
  const man = exp < 2 ? (s >> 1) & 15 : (s >> exp) & 15
  return (sign | exp << 4 | man) ^ 0x55
}
registerProcessor('mic', class extends AudioWorkletProcessor {
  buf = new Uint8Array(320)
  n = 0
  process([[ch]]) {
    for (const v of ch || []) {
      this.buf[this.n++] = alaw(v)
      if (this.n === 320) { this.port.postMessage(this.buf.slice()); this.n = 0 }
    }
    return true
  }
})
