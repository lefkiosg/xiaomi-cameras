package app

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"

	"github.com/AlexxIT/go2rtc/pkg/core"
	"github.com/AlexxIT/go2rtc/pkg/h264"
	"github.com/AlexxIT/go2rtc/pkg/h264/annexb"
	"github.com/AlexxIT/go2rtc/pkg/h265"
	"github.com/AlexxIT/go2rtc/pkg/iso"
	"github.com/AlexxIT/go2rtc/pkg/mp4"
)

const (
	videoClock = 90000
	audioClock = 48000
	opusFrame  = 1920 // 40 ms

	audioWait = 1200 // ms of video to buffer while waiting for the first audio
	audioLost = 3000 // ms of video without audio before going on without it
)

func videoCodec(f frame) *core.Codec {
	if f.codec == codecH264 {
		return h264.AVCCToCodec(annexb.EncodeToAVCC(f.data))
	}
	return h265.AVCCToCodec(annexb.EncodeToAVCC(f.data))
}

func opusCodec() *core.Codec {
	return &core.Codec{Name: core.CodecOpus, ClockRate: audioClock, Channels: 2}
}

// track turns camera timestamps into a continuous media timeline.
type track struct {
	clock uint64
	ts    uint64 // last camera timestamp
	dur   uint64 // last frame duration
	dts   uint64
}

// next returns the decode time of a frame that starts at ts (milliseconds).
func (t *track) next(ts, defaultDur uint64) uint64 {
	if t.dur == 0 { // first frame
		t.ts, t.dur = ts, defaultDur
		return t.dts
	}
	if ts > t.ts && ts-t.ts < 5000 {
		t.dur = (ts - t.ts) * t.clock / 1000
	} else {
		t.dur = defaultDur // the camera restarted its clock
	}
	t.ts = ts
	t.dts += t.dur
	return t.dts
}

// fmp4 packs live frames for Media Source Extensions. A new init segment is
// issued whenever the set of tracks or the video format changes.
type fmp4 struct {
	out      func(mime string, init []byte) error // new stream
	seg      func(b []byte) error
	index    uint32
	started  bool
	audio    bool
	codec    uint32
	params   string
	pending  []frame
	firstTS  uint64
	video    track
	sound    track
	soundRef uint64 // video timestamp when audio was last seen
	videoTS  uint64
}

func (m *fmp4) push(f frame) error {
	if f.codec != codecH264 && f.codec != codecH265 {
		if f.codec != codecOpus {
			return nil // not playable by browsers
		}
		m.soundRef = m.videoTS
		if m.started && !m.audio && m.videoTS-m.firstTS > audioWait {
			m.started, m.pending = false, nil // audio arrived late: restart with it at the next keyframe
			m.audio = true
			return nil
		}
		if m.started {
			if m.audio {
				return m.write(f)
			}
			return nil
		}
		if len(m.pending) > 0 {
			m.pending = append(m.pending, f)
			return m.start(true)
		}
		return nil
	}
	m.videoTS = f.ts
	if m.started && f.key {
		if c := videoCodec(f); c.FmtpLine != m.params || f.codec != m.codec {
			m.started, m.pending = false, nil
		}
	}
	if m.started && m.audio && f.key && f.ts > m.soundRef && f.ts-m.soundRef > audioLost {
		m.started, m.audio, m.pending = false, false, nil
	}
	if m.started {
		return m.write(f)
	}
	if len(m.pending) == 0 {
		if !f.key {
			return nil
		}
		m.firstTS = f.ts
	}
	m.pending = append(m.pending, f)
	if f.ts < m.firstTS || f.ts-m.firstTS >= audioWait || len(m.pending) > 120 {
		return m.start(false)
	}
	return nil
}

func (m *fmp4) start(audio bool) error {
	first := m.pending[0]
	vc := videoCodec(first)
	codecs := []*core.Codec{vc}
	if audio {
		codecs = append(codecs, opusCodec())
	}
	mux := &mp4.Muxer{}
	for _, c := range codecs {
		mux.AddTrack(c)
	}
	init, err := mux.GetInit()
	if err != nil {
		return err
	}
	m.started, m.audio, m.codec, m.params = true, audio, first.codec, vc.FmtpLine
	m.index, m.video, m.sound = 0, track{clock: videoClock}, track{clock: audioClock}
	m.soundRef = m.videoTS
	if err = m.out(mp4.ContentType(codecs), init); err != nil {
		return err
	}
	pending := m.pending
	m.pending = nil
	for _, f := range pending {
		if err = m.write(f); err != nil {
			return err
		}
	}
	return nil
}

func (m *fmp4) write(f frame) error {
	m.index++
	data, id, flags := f.data, uint32(2), uint32(iso.SampleAudio)
	var dts, dur uint64
	if f.codec == codecOpus {
		if m.sound.dur == 0 { // line the first sound up with the picture
			m.sound.dts = m.video.dts * audioClock / videoClock
		}
		dts, dur = m.sound.next(f.ts, opusFrame), opusFrame
	} else {
		data, id, flags = annexb.EncodeToAVCC(f.data), 1, iso.SampleVideoNonIFrame
		if f.key {
			flags = iso.SampleVideoIFrame
		}
		dts = m.video.next(f.ts, videoClock/15)
		dur = min(m.video.dur, videoClock/2)
	}
	mv := iso.NewMovie(256 + len(data))
	mv.WriteMovieFragment(m.index, id, uint32(dur), uint32(len(data)), flags, dts, 0)
	mv.WriteData(data)
	return m.seg(mv.Bytes())
}

type sample struct {
	off  uint64
	size uint32
	dur  uint32
	key  bool
}

// mp4File records frames to an ordinary, seekable MP4 file.
type mp4File struct {
	f     *os.File
	path  string // final name; the file is ".part" until closed
	off   uint64
	video *core.Codec
	v, a  []sample
	vt    track
	at    track
}

func createMP4(path string) (*mp4File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.Create(path + ".part")
	if err != nil {
		return nil, err
	}
	mv := iso.NewMovie(64)
	mv.WriteFileType()
	head := mv.Bytes()
	// 64-bit mdat, its size is filled in by close
	head = append(head, 0, 0, 0, 1, 'm', 'd', 'a', 't', 0, 0, 0, 0, 0, 0, 0, 0)
	if _, err = f.Write(head); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &mp4File{f: f, path: path, off: uint64(len(head)),
		vt: track{clock: videoClock}, at: track{clock: audioClock}}, nil
}

func (m *mp4File) push(f frame) error {
	list, t, def := &m.v, &m.vt, uint64(videoClock/15)
	data := f.data
	switch f.codec {
	case codecH264, codecH265:
		if m.video == nil {
			if !f.key {
				return nil
			}
			m.video = videoCodec(f)
		}
		data = annexb.EncodeToAVCC(f.data)
	case codecOpus:
		if m.video == nil {
			return nil
		}
		list, t, def = &m.a, &m.at, opusFrame
	default:
		return nil
	}
	t.next(f.ts, def)
	if n := len(*list); n > 0 {
		(*list)[n-1].dur = uint32(t.dur)
	}
	if _, err := m.f.Write(data); err != nil {
		return err
	}
	*list = append(*list, sample{m.off, uint32(len(data)), uint32(def), f.key})
	m.off += uint64(len(data))
	return nil
}

// close writes the index and gives the file its final name.
func (m *mp4File) close() error {
	if m.video == nil {
		_ = m.f.Close()
		_ = os.Remove(m.f.Name())
		return errors.New("nothing was recorded")
	}
	_, err := m.f.Write(m.moov())
	if err == nil {
		mv := iso.NewMovie(64)
		mv.WriteFileType()
		start := len(mv.Bytes())
		_, err = m.f.WriteAt(binary.BigEndian.AppendUint64(nil, m.off-uint64(start)), int64(start+8))
	}
	if e := m.f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(m.f.Name(), m.path)
}

func total(s []sample) (n uint64) {
	for _, x := range s {
		n += uint64(x.dur)
	}
	return
}

func (m *mp4File) moov() []byte {
	mv := iso.NewMovie(4096 + 24*(len(m.v)+len(m.a)))
	mv.StartAtom("moov")
	at := len(mv.Bytes())
	mv.WriteMovieHeader()
	ms := uint32(total(m.v) * 1000 / videoClock)
	put32(mv, at+24, ms)

	var w, h uint16
	var conf []byte
	if m.video.Name == core.CodecH264 {
		sps, pps := h264.GetParameterSet(m.video.FmtpLine)
		if s := h264.DecodeSPS(sps); s != nil {
			w, h = s.Size()
		}
		conf = h264.EncodeConfig(sps, pps)
	} else {
		vps, sps, pps := h265.GetParameterSet(m.video.FmtpLine)
		if s := h265.DecodeSPS(sps); s != nil {
			w, h = s.Size()
		}
		conf = h265.EncodeConfig(vps, sps, pps)
	}
	if w == 0 || h == 0 {
		w, h = 1920, 1080
	}
	m.trak(mv, 1, videoClock, ms, m.v, w, h, func() { mv.WriteVideo(m.video.Name, w, h, conf) })
	if len(m.a) > 0 {
		m.trak(mv, 2, audioClock, uint32(total(m.a)*1000/audioClock), m.a, 0, 0, func() {
			mv.WriteAudio(core.CodecOpus, 2, audioClock, nil)
		})
	}
	mv.EndAtom()
	return mv.Bytes()
}

func put32(mv *iso.Movie, at int, v uint32) { binary.BigEndian.PutUint32(mv.Bytes()[at:], v) }

func (m *mp4File) trak(mv *iso.Movie, id, clock, ms uint32, list []sample, w, h uint16, desc func()) {
	table := func(name string, body func()) {
		mv.StartAtom(name)
		mv.WriteUint32(0) // version, flags
		body()
		mv.EndAtom()
	}
	mv.StartAtom("trak")
	at := len(mv.Bytes())
	mv.WriteTrackHeader(id, w, h)
	put32(mv, at+28, ms)
	mv.StartAtom("mdia")
	at = len(mv.Bytes())
	mv.WriteMediaHeader(clock)
	put32(mv, at+24, uint32(total(list)))
	if w > 0 {
		mv.WriteMediaHandler("vide", "VideoHandler")
	} else {
		mv.WriteMediaHandler("soun", "SoundHandler")
	}
	mv.StartAtom("minf")
	if w > 0 {
		mv.WriteVideoMediaInfo()
	} else {
		mv.WriteAudioMediaInfo()
	}
	mv.WriteDataInfo()
	mv.StartAtom("stbl")
	table("stsd", func() { mv.WriteUint32(1); desc() })
	table("stts", func() {
		type run struct{ n, dur uint32 }
		var runs []run
		for _, s := range list {
			if n := len(runs); n > 0 && runs[n-1].dur == s.dur {
				runs[n-1].n++
			} else {
				runs = append(runs, run{1, s.dur})
			}
		}
		mv.WriteUint32(uint32(len(runs)))
		for _, r := range runs {
			mv.WriteUint32(r.n)
			mv.WriteUint32(r.dur)
		}
	})
	if w > 0 {
		table("stss", func() {
			var keys []uint32
			for i, s := range list {
				if s.key {
					keys = append(keys, uint32(i+1))
				}
			}
			mv.WriteUint32(uint32(len(keys)))
			for _, k := range keys {
				mv.WriteUint32(k)
			}
		})
	}
	table("stsc", func() { // one sample per chunk
		mv.WriteUint32(1)
		mv.WriteUint32(1)
		mv.WriteUint32(1)
		mv.WriteUint32(1)
	})
	table("stsz", func() {
		mv.WriteUint32(0)
		mv.WriteUint32(uint32(len(list)))
		for _, s := range list {
			mv.WriteUint32(s.size)
		}
	})
	table("co64", func() {
		mv.WriteUint32(uint32(len(list)))
		for _, s := range list {
			mv.WriteUint64(s.off)
		}
	})
	mv.EndAtom() // stbl
	mv.EndAtom() // minf
	mv.EndAtom() // mdia
	mv.EndAtom() // trak
}
