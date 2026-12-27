package app

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xiaomi-cameras/internal/miss"
	"xiaomi-cameras/internal/store"
)

// H.264 parameter sets and slices in Annex B form.
var (
	sps = []byte{0, 0, 0, 1, 0x67, 0x64, 0, 0x1f, 0xac, 0xd9, 0x40, 0x50, 5, 0xbb, 1, 0x10, 0, 0, 3, 0, 0x10, 0, 0, 3, 3, 0xc0, 0xf1, 0x83, 0x19, 0x60}
	pps = []byte{0, 0, 0, 1, 0x68, 0xeb, 0xe3, 0xcb, 0x22, 0xc0}
)

func key(ts uint64) frame {
	b := append(append(append([]byte{}, sps...), pps...), 0, 0, 0, 1, 0x65, 0x88, 0x84, 1, 2)
	return frame{codec: codecH264, key: true, ts: ts, data: b}
}
func delta(ts uint64) frame {
	return frame{codec: codecH264, ts: ts, data: []byte{0, 0, 0, 1, 0x41, 0x9a, 1, 2, 3}}
}
func sound(ts uint64) frame { return frame{codec: codecOpus, ts: ts, data: []byte{1, 2, 3}} }

func TestKeyframes(t *testing.T) {
	if !isKeyframe(codecH264, key(0).data) || isKeyframe(codecH264, delta(0).data) {
		t.Error("H.264")
	}
	if !isKeyframe(codecH265, []byte{0, 0, 0, 1, 0x40, 1, 2}) || !isKeyframe(codecH265, []byte{0, 0, 1, 0x26, 1, 2}) ||
		isKeyframe(codecH265, []byte{0, 0, 0, 1, 0x02, 1, 2}) {
		t.Error("H.265")
	}
}

func TestTrackSurvivesClockReset(t *testing.T) {
	tr := track{clock: 1000}
	var got []uint64
	for _, ts := range []uint64{100000, 100066, 100200, 5, 71} {
		got = append(got, tr.next(ts, 50))
	}
	for i, want := range []uint64{0, 66, 200, 250, 316} {
		if got[i] != want {
			t.Fatalf("got %v", got)
		}
	}
}

func TestLiveStreamTracks(t *testing.T) {
	var mimes []string
	var segs int
	m := &fmp4{
		out: func(mime string, _ []byte) error { mimes = append(mimes, mime); return nil },
		seg: func([]byte) error { segs++; return nil },
	}
	push := func(f frame) {
		if err := m.push(f); err != nil {
			t.Fatal(err)
		}
	}
	push(delta(0)) // nothing can be shown before a keyframe
	push(key(100))
	push(delta(166))
	if len(mimes) != 0 {
		t.Fatal("must wait for sound")
	}
	push(sound(170))
	if len(mimes) != 1 || !strings.Contains(mimes[0], "opus") || segs != 3 {
		t.Fatal(mimes, segs)
	}
	// Sound stops: the picture must go on without it.
	push(key(2000))
	push(key(6000))
	push(delta(6700))
	push(delta(7400))
	if len(mimes) != 2 || strings.Contains(mimes[1], "opus") {
		t.Fatal(mimes)
	}
}

func TestLiveStreamWithoutSound(t *testing.T) {
	var mime string
	m := &fmp4{out: func(s string, _ []byte) error { mime = s; return nil }, seg: func([]byte) error { return nil }}
	for ts := uint64(0); ts <= audioWait; ts += 100 {
		f := delta(ts)
		if ts == 0 {
			f = key(0)
		}
		_ = m.push(f)
	}
	if mime == "" || strings.Contains(mime, "opus") {
		t.Fatal(mime)
	}
}

func TestRecordingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "x.mp4")
	m, err := createMP4(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []frame{sound(0), delta(0), key(100), sound(100), delta(200), sound(140), delta(300)} {
		if err = m.push(f); err != nil {
			t.Fatal(err)
		}
	}
	if err = m.close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var boxes []string
	for at := uint64(0); at < uint64(len(b)); {
		n := uint64(binary.BigEndian.Uint32(b[at:]))
		if n == 1 {
			n = binary.BigEndian.Uint64(b[at+8:])
		}
		boxes = append(boxes, string(b[at+4:at+8]))
		at += n
	}
	if strings.Join(boxes, " ") != "ftyp mdat moov" {
		t.Fatal(boxes)
	}
	if len(m.v) != 3 || len(m.a) != 2 || m.v[0].dur != 9000 || string(b[m.a[0].off:m.a[0].off+3]) != "\x01\x02\x03" {
		t.Fatalf("%+v %+v", m.v, m.a)
	}

	empty, _ := createMP4(path + "2.mp4")
	if empty.close() == nil {
		t.Fatal("an empty recording must be reported")
	}
	if _, err = os.Stat(path + "2.mp4.part"); err == nil {
		t.Fatal("left a file behind")
	}
}

func TestGuard(t *testing.T) {
	const host = "127.0.0.1:28450"
	h := guard(host, "secret", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for name, c := range map[string]struct {
		host   string
		header [2]string
		cookie string
		want   int
	}{
		"window":           {host, [2]string{"Sec-Fetch-Site", "same-origin"}, "secret", 204},
		"second start":     {host, [2]string{"X-Access-Key", "secret"}, "", 204},
		"no key":           {host, [2]string{}, "", 403},
		"wrong key":        {host, [2]string{}, "other", 403},
		"DNS rebinding":    {"evil.example:28450", [2]string{}, "secret", 403},
		"other site":       {host, [2]string{"Origin", "http://evil.example"}, "secret", 403},
		"other local port": {host, [2]string{"Sec-Fetch-Site", "same-site"}, "secret", 403},
	} {
		r := httptest.NewRequest("GET", "/api/state", nil)
		r.Host = c.host
		if c.header[0] != "" {
			r.Header.Set(c.header[0], c.header[1])
		}
		if c.cookie != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: c.cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
}

func TestControlValues(t *testing.T) {
	for _, m := range models {
		seen := map[string]bool{}
		for _, c := range m.controls {
			if seen[c.Key] {
				t.Errorf("%s: %s twice", m.name, c.Key)
			}
			seen[c.Key] = true
		}
	}
	on, night, vol := sw("a", "", "", 1, 1), sw("b", "", "", 1, 1).choice(nightModes...), sw("c", "", "", 1, 1).between(0, 100, "%")
	for _, c := range []struct {
		c  control
		v  any
		ok bool
	}{{on, true, true}, {on, 1.0, false}, {night, 2.0, true}, {night, 3.0, false}, {night, true, false}, {vol, 100.0, true}, {vol, 101.0, false}, {vol, 1.5, false}, {vol, "5", false}} {
		if _, err := c.c.check(c.v); (err == nil) != c.ok {
			t.Errorf("%s %v: %v", c.c.Kind, c.v, err)
		}
	}
}

func testCamera(t *testing.T) *Camera {
	d := t.TempDir()
	a := New(store.Dir(filepath.Join(d, "cfg")), store.Dir(filepath.Join(d, "cache")), filepath.Join(d, "lib [x]"))
	c := &Camera{Did: "1", Name: `Gate: "A"`, app: a}
	c.clips, c.live = &clipStore{cam: c, busy: make(chan struct{}, 1)}, newLive(c)
	c.vectors = &vectorStore{cam: c}
	c.power, c.detect, c.alerted, c.baseOnline = &powerLog{cam: c}, &detectLog{cam: c}, map[kindSet]int64{}, true
	return c
}

func TestLibrary(t *testing.T) {
	c := testCamera(t)
	x := miss.Clip{Start: 1798207709, Duration: 18}
	c.clips.card = []miss.Clip{x, {Start: 1798207800, Duration: 5}}
	if err := store.WriteFile(c.clips.libraryFile(x), []byte("video")); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteFile(c.clips.libraryFile(miss.Clip{Start: 1798000000, Duration: 7}), []byte("old")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.detect.add([]detection{{Time: x.Start + 4, Kind: person, Name: "person"}, {Time: x.Start + 20, Kind: pet, Name: "pet"}, {Time: x.Start + 60, Kind: pet, Name: "pet"}}); err != nil {
		t.Fatal(err)
	}
	got := c.clips.list()
	want := []Clip{{1798000000, 7, false, true, 0}, {x.Start, 18, true, true, person | pet}, {1798207800, 5, true, false, 0}}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("%+v", got)
	}
	p, err := c.clips.video(context.Background(), x.Start, true)
	if err != nil || p != c.clips.libraryFile(x) {
		t.Fatal("must reuse the saved copy", p, err)
	}
}

func TestTrimCache(t *testing.T) {
	d := t.TempDir()
	for i, n := range []string{"old", "mid", "new"} {
		p := filepath.Join(d, n)
		_ = os.WriteFile(p, make([]byte, 10), 0o600)
		at := time.Now().Add(time.Duration(i-5) * time.Hour)
		_ = os.Chtimes(p, at, at)
	}
	trimCache(d, 20)
	left, _ := os.ReadDir(d)
	if len(left) != 2 || left[0].Name() != "mid" {
		t.Fatal(left)
	}
}

func TestFanOut(t *testing.T) {
	c := testCamera(t)
	l := c.live
	l.cancel = func() {} // pretend it is connected
	early := l.join()
	send := func(seq uint32, f frame) {
		l.onPacket(&miss.Packet{Codec: f.codec, Seq: seq, Timestamp: f.ts, Payload: f.data})
	}
	send(1, delta(0)) // undecodable without a keyframe
	send(2, key(100))
	send(2, key(100)) // the relay repeats packets
	send(3, delta(200))
	late := l.join()
	if len(early.frames) != 2 || len(late.frames) != 2 {
		t.Fatal(len(early.frames), len(late.frames))
	}
	for i := uint32(0); i < viewerQueue; i++ { // nobody reads: must not block
		send(4+i, delta(uint64(300+i)))
	}
	if !early.skip {
		t.Fatal("a viewer that lost frames must wait for a keyframe")
	}
}
