package app

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// This file reads MP4 files, both ordinary ones and the fragmented kind the
// cameras write, and joins or trims them without touching picture or sound.

var errBadMP4 = errors.New("the video file is damaged or of an unknown kind")

type mp4Sample struct {
	sample
	cto int32 // composition offset
}

type mp4Track struct {
	id    uint32
	video bool
	clock uint32
	desc  []byte // stsd box, copied as it is
	w, h  uint32 // 16.16 fixed point, from tkhd
	list  []mp4Sample
	trex  struct{ dur, size, flags uint32 }
}

func (t *mp4Track) length() (n uint64) {
	for _, s := range t.list {
		n += uint64(s.dur)
	}
	return n
}

// boxes calls f for each box in b with its content and the offset of the box.
func boxes(b []byte, f func(name string, body []byte, at int) error) error {
	for at := 0; at+8 <= len(b); {
		n, head := uint64(binary.BigEndian.Uint32(b[at:])), 8
		if n == 1 {
			if at+16 > len(b) {
				return errBadMP4
			}
			n, head = binary.BigEndian.Uint64(b[at+8:]), 16
		} else if n == 0 { // up to the end
			n = uint64(len(b) - at)
		}
		if n < uint64(head) || n > uint64(len(b)-at) {
			return errBadMP4
		}
		if err := f(string(b[at+4:at+8]), b[at+head:at+int(n)], at); err != nil {
			return err
		}
		at += int(n)
	}
	return nil
}

func child(b []byte, path ...string) (out []byte) {
	for _, name := range path {
		out = nil
		_ = boxes(b, func(n string, body []byte, _ int) error {
			if n == name && out == nil {
				out = body
			}
			return nil
		})
		b = out
	}
	return out
}

// words reads big-endian numbers and remembers running out of data.
type words struct {
	b   []byte
	bad bool
}

func (w *words) u32() uint32 {
	if len(w.b) < 4 {
		w.bad, w.b = true, nil
		return 0
	}
	v := binary.BigEndian.Uint32(w.b)
	w.b = w.b[4:]
	return v
}
func (w *words) skip(n int) {
	if len(w.b) < n {
		w.bad, w.b = true, nil
		return
	}
	w.b = w.b[n:]
}

// parseMP4 lists the video track and, if there is one, the sound track.
func parseMP4(b []byte) (v, a *mp4Track, err error) {
	moov := child(b, "moov")
	if moov == nil {
		return nil, nil, errBadMP4
	}
	tracks := map[uint32]*mp4Track{}
	err = boxes(moov, func(name string, body []byte, _ int) error {
		if name != "trak" {
			return nil
		}
		t, err := parseTrack(body)
		if err != nil || t == nil {
			return err
		}
		tracks[t.id] = t
		if t.video && v == nil {
			v = t
		} else if !t.video && a == nil {
			a = t
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if mvex := child(moov, "mvex"); mvex != nil {
		_ = boxes(mvex, func(name string, body []byte, _ int) error {
			w := words{b: body}
			w.u32()
			if t := tracks[w.u32()]; name == "trex" && t != nil {
				w.u32()
				t.trex.dur, t.trex.size, t.trex.flags = w.u32(), w.u32(), w.u32()
			}
			return nil
		})
	}
	err = boxes(b, func(name string, body []byte, at int) error {
		if name != "moof" {
			return nil
		}
		return boxes(body, func(name string, body []byte, _ int) error {
			if name != "traf" {
				return nil
			}
			return parseFragment(body, uint64(at), tracks)
		})
	})
	if err != nil {
		return nil, nil, err
	}
	if v == nil || len(v.list) == 0 {
		return nil, nil, errBadMP4
	}
	if a != nil && len(a.list) == 0 {
		a = nil
	}
	for _, t := range []*mp4Track{v, a} {
		if t == nil {
			continue
		}
		for _, s := range t.list {
			if s.off > uint64(len(b)) || uint64(s.size) > uint64(len(b))-s.off {
				return nil, nil, errBadMP4 // cut short
			}
		}
	}
	return v, a, nil
}

func parseTrack(b []byte) (*mp4Track, error) {
	t := &mp4Track{}
	kind := child(b, "mdia", "hdlr")
	if len(kind) < 12 {
		return nil, errBadMP4
	}
	switch string(kind[8:12]) {
	case "vide":
		t.video = true
	case "soun":
	default:
		return nil, nil
	}
	tkhd, mdhd := words{b: child(b, "tkhd")}, words{b: child(b, "mdia", "mdhd")}
	wide := func(w *words) int { // times are 64 bit in version 1
		if w.u32()>>24 == 1 {
			return 16
		}
		return 8
	}
	tkhd.skip(wide(&tkhd))
	t.id = tkhd.u32()
	if n := len(tkhd.b); n >= 8 {
		t.w, t.h = binary.BigEndian.Uint32(tkhd.b[n-8:]), binary.BigEndian.Uint32(tkhd.b[n-4:])
	}
	mdhd.skip(wide(&mdhd))
	t.clock = mdhd.u32()
	stbl := child(b, "mdia", "minf", "stbl")
	t.desc = child(stbl, "stsd")
	if tkhd.bad || mdhd.bad || t.clock == 0 || len(t.desc) < 16 {
		return nil, errBadMP4
	}
	return t, t.parseTables(stbl)
}

// parseTables reads the index of an ordinary file. In a fragmented one it is
// empty.
func (t *mp4Track) parseTables(stbl []byte) error {
	table := func(name string) *words {
		w := &words{b: child(stbl, name)}
		if len(w.b) >= 4 {
			w.u32()
		}
		return w
	}
	sizes := table("stsz")
	same, n := sizes.u32(), sizes.u32()
	if sizes.bad || n == 0 {
		return nil
	}
	if same == 0 && uint64(n) > uint64(len(sizes.b)/4) || n > 1<<24 {
		return errBadMP4
	}
	t.list = make([]mp4Sample, n)
	for i := range t.list {
		if t.list[i].size = same; same == 0 {
			t.list[i].size = sizes.u32()
		}
	}
	runs := func(name string, f func(s *mp4Sample, v uint32)) {
		w := table(name)
		i := 0
		for k := w.u32(); k > 0 && !w.bad; k-- {
			for c, v := w.u32(), w.u32(); c > 0 && i < len(t.list); c-- {
				f(&t.list[i], v)
				i++
			}
		}
	}
	runs("stts", func(s *mp4Sample, v uint32) { s.dur = v })
	runs("ctts", func(s *mp4Sample, v uint32) { s.cto = int32(v) })
	if child(stbl, "stss") == nil {
		for i := range t.list {
			t.list[i].key = true
		}
	} else {
		w := table("stss")
		for k := w.u32(); k > 0 && !w.bad; k-- {
			if i := w.u32(); i > 0 && int(i) <= len(t.list) {
				t.list[i-1].key = true
			}
		}
	}
	var chunks []uint64
	if co := child(stbl, "co64"); co != nil {
		w := table("co64")
		for k := w.u32(); k > 0 && !w.bad; k-- {
			hi := uint64(w.u32())
			chunks = append(chunks, hi<<32|uint64(w.u32()))
		}
	} else {
		w := table("stco")
		for k := w.u32(); k > 0 && !w.bad; k-- {
			chunks = append(chunks, uint64(w.u32()))
		}
	}
	w := table("stsc")
	type run struct{ first, per uint32 }
	var plan []run
	for k := w.u32(); k > 0 && !w.bad; k-- {
		plan = append(plan, run{w.u32(), w.u32()})
		w.u32()
	}
	i := 0
	for c, off := range chunks {
		for len(plan) > 1 && uint32(c+1) >= plan[1].first {
			plan = plan[1:]
		}
		if len(plan) == 0 {
			break
		}
		for k := plan[0].per; k > 0 && i < len(t.list); k-- {
			t.list[i].off = off
			off += uint64(t.list[i].size)
			i++
		}
	}
	if i < len(t.list) {
		return errBadMP4
	}
	return nil
}

func parseFragment(b []byte, moof uint64, tracks map[uint32]*mp4Track) error {
	w := words{b: child(b, "tfhd")}
	flags := w.u32()
	t := tracks[w.u32()]
	if w.bad || t == nil {
		return nil
	}
	base, def := moof, t.trex
	if flags&1 != 0 {
		base = uint64(w.u32())<<32 | uint64(w.u32())
	}
	if flags&2 != 0 {
		w.u32()
	}
	for _, x := range []struct {
		bit uint32
		to  *uint32
	}{{8, &def.dur}, {0x10, &def.size}, {0x20, &def.flags}} {
		if flags&x.bit != 0 {
			*x.to = w.u32()
		}
	}
	next := base
	return boxes(b, func(name string, body []byte, _ int) error {
		if name != "trun" {
			return nil
		}
		w := words{b: body}
		flags, n := w.u32(), w.u32()
		if flags&1 != 0 {
			next = uint64(int64(base) + int64(int32(w.u32())))
		}
		first := def.flags
		if flags&4 != 0 {
			first = w.u32()
		}
		if n > 1<<20 {
			return errBadMP4
		}
		for i := uint32(0); i < n; i++ {
			dur, size, bits, cto := def.dur, def.size, def.flags, uint32(0)
			if i == 0 {
				bits = first
			}
			if flags&0x100 != 0 {
				dur = w.u32()
			}
			if flags&0x200 != 0 {
				size = w.u32()
			}
			if flags&0x400 != 0 {
				bits = w.u32()
			}
			if flags&0x800 != 0 {
				cto = w.u32()
			}
			if w.bad {
				return errBadMP4
			}
			t.list = append(t.list, mp4Sample{sample{next, size, dur, !t.video || bits&0x10000 == 0}, int32(cto)})
			next += uint64(size)
		}
		return nil
	})
}

var (
	errOtherFormat = errors.New("these clips were recorded in different formats")
	errFilmWrite   = errors.New("the film could not be written")
)

// film writes a video made of parts of others.
type film struct {
	f     *os.File
	path  string
	off   uint64
	v, a  *mp4Track // what is written so far
	skip  uint64    // of the first part, in the video clock: hidden by an edit list
	parts int
}

func createFilm(path string) (*film, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.Create(path + ".part")
	if err != nil {
		return nil, err
	}
	head := append(box("ftyp", []byte("isom\x00\x00\x02\x00isomiso6mp41")), 0, 0, 0, 1, 'm', 'd', 'a', 't', 0, 0, 0, 0, 0, 0, 0, 0)
	if _, err = f.Write(head); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &film{f: f, path: path, off: uint64(len(head))}, nil
}

func (m *film) abort() {
	_ = m.f.Close()
	_ = os.Remove(m.f.Name())
}

// add appends the part of an MP4 file between two moments in seconds. to 0
// means its end. Only the first part can begin between two keyframes.
func (m *film) add(b []byte, from, to float64) error {
	v, a, err := parseMP4(b)
	if err != nil {
		return err
	}
	if m.v != nil && (!bytes.Equal(m.v.desc, v.desc) || m.v.clock != v.clock) {
		return errOtherFormat
	}
	begin, end := uint64(from*float64(v.clock)), v.length()
	if to > 0 {
		end = min(end, uint64(to*float64(v.clock)))
	}
	if begin >= end {
		return errors.New("choose an end after the start")
	}
	// The picture needs the keyframe before.
	first, last, at, key := 0, len(v.list), uint64(0), uint64(0)
	for i, s := range v.list {
		if at <= begin && s.key {
			first, key = i, at
		}
		if at >= end {
			last = i
			break
		}
		at += uint64(s.dur)
	}
	if !v.list[first].key {
		return errBadMP4
	}
	if m.v == nil {
		m.v = &mp4Track{video: true, clock: v.clock, desc: v.desc, w: v.w, h: v.h}
		m.skip = begin - key
		if a != nil {
			m.a = &mp4Track{clock: a.clock, desc: a.desc}
		}
	}
	if err = m.copy(m.v, b, v.list[first:last]); err != nil {
		return err
	}
	if m.a != nil && a != nil && a.clock == m.a.clock && bytes.Equal(a.desc, m.a.desc) {
		lo, hi := key*uint64(a.clock)/uint64(v.clock), end*uint64(a.clock)/uint64(v.clock)
		var pick []mp4Sample
		at = 0
		for _, s := range a.list {
			if at >= lo && at < hi {
				pick = append(pick, s)
			}
			at += uint64(s.dur)
		}
		if err = m.copy(m.a, b, pick); err != nil {
			return err
		}
	}
	// Sound and picture of a part rarely end together. The last sound lasts
	// until the next part begins, or they would drift apart.
	if m.a != nil && len(m.a.list) > 0 {
		want, have := m.v.length()*uint64(m.a.clock)/uint64(m.v.clock), m.a.length()
		s := &m.a.list[len(m.a.list)-1]
		s.dur = uint32(max(1, int64(s.dur)+int64(want)-int64(have)))
	}
	m.parts++
	return nil
}

func (m *film) copy(t *mp4Track, b []byte, list []mp4Sample) error {
	var out bytes.Buffer
	for _, s := range list {
		out.Write(b[s.off : s.off+uint64(s.size)])
		s.off = m.off
		m.off += uint64(s.size)
		t.list = append(t.list, s)
	}
	if _, err := m.f.Write(out.Bytes()); err != nil {
		return fmt.Errorf("%w: %w", errFilmWrite, err)
	}
	return nil
}

func (m *film) close() error {
	if m.v == nil {
		m.abort()
		return errors.New("there is nothing in this film")
	}
	head := uint64(len(box("ftyp", make([]byte, 20))))
	_, err := m.f.Write(m.index())
	if err == nil {
		_, err = m.f.WriteAt(binary.BigEndian.AppendUint64(nil, m.off-head), int64(head+8))
	}
	if err == nil {
		err = m.f.Sync()
	}
	if e := m.f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(m.f.Name())
		return err
	}
	return os.Rename(m.f.Name(), m.path)
}

func (m *film) seconds() float64 {
	return float64(m.v.length()-m.skip) / float64(m.v.clock)
}

/* writing */

func box(name string, body ...[]byte) []byte {
	n := 8
	for _, b := range body {
		n += len(b)
	}
	out := append(binary.BigEndian.AppendUint32(make([]byte, 0, n), uint32(n)), name...)
	for _, b := range body {
		out = append(out, b...)
	}
	return out
}

func nums(v ...uint32) []byte {
	out := make([]byte, 0, 4*len(v))
	for _, x := range v {
		out = binary.BigEndian.AppendUint32(out, x)
	}
	return out
}

var unity = nums(0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000)

func (m *film) index() []byte {
	ms := uint32(m.seconds() * 1000)
	kids := [][]byte{box("mvhd", nums(0, 0, 0, 1000, ms, 0x10000, 0x01000000, 0, 0), unity, nums(0, 0, 0, 0, 0, 0, 3)),
		m.v.box(1, ms, m.skip)}
	if m.a != nil && len(m.a.list) > 0 {
		kids = append(kids, m.a.box(2, ms, m.skip*uint64(m.a.clock)/uint64(m.v.clock)))
	}
	return box("moov", kids...)
}

func (t *mp4Track) box(id, ms uint32, skip uint64) []byte {
	volume, handler, media := uint32(0x01000000), "soun", box("smhd", nums(0, 0))
	if t.video {
		volume, handler, media = 0, "vide", box("vmhd", nums(1, 0, 0))
	}
	n := uint32(len(t.list))
	// runs of equal values
	pack := func(f func(mp4Sample) uint32) []byte {
		var out []uint32
		for _, s := range t.list {
			if k := len(out); k > 0 && out[k-1] == f(s) {
				out[k-2]++
			} else {
				out = append(out, 1, f(s))
			}
		}
		return append(nums(0, uint32(len(out)/2)), nums(out...)...)
	}
	sizes, places, keys := nums(0, 0, n), nums(0, n), []uint32{}
	moved := false
	for i, s := range t.list {
		sizes = binary.BigEndian.AppendUint32(sizes, s.size)
		places = binary.BigEndian.AppendUint64(places, s.off)
		if s.key {
			keys = append(keys, uint32(i+1))
		}
		moved = moved || s.cto != 0
	}
	tables := [][]byte{box("stsd", t.desc), box("stts", pack(func(s mp4Sample) uint32 { return s.dur }))}
	if moved {
		ctts := pack(func(s mp4Sample) uint32 { return uint32(s.cto) })
		ctts[0] = 1 // offsets may be negative
		tables = append(tables, box("ctts", ctts))
	}
	if t.video {
		tables = append(tables, box("stss", nums(0, uint32(len(keys))), nums(keys...)))
	}
	tables = append(tables, box("stsc", nums(0, 1, 1, 1, 1)), box("stsz", sizes), box("co64", places))
	edit := []byte{}
	if skip > 0 {
		edit = box("edts", box("elst", nums(0, 1, ms, uint32(skip), 0x10000)))
	}
	return box("trak",
		box("tkhd", nums(3, 0, 0, id, 0, ms, 0, 0, 0, volume), unity, nums(t.w, t.h)), edit,
		box("mdia", box("mdhd", nums(0, 0, 0, t.clock, uint32(t.length()), 0x55c40000)),
			box("hdlr", nums(0, 0), []byte(handler), nums(0, 0, 0), []byte{0}),
			box("minf", media, box("dinf", box("dref", nums(0, 1), box("url ", nums(1)))), box("stbl", tables...))))
}
