package app

import (
	"encoding/json"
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

// listed makes the test camera known to its app.
func listed(t *testing.T) *Camera {
	c := testCamera(t)
	c.gone, c.saver.cam, c.app.cams = make(chan struct{}), c, []*Camera{c}
	return c
}

func put(t *testing.T, path string, at time.Time) string {
	t.Helper()
	if err := store.WriteFile(path, []byte("video")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return path
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestCleanUpKeepsWhatMatters(t *testing.T) {
	c, now := listed(t), time.Now()
	ago := func(days int) time.Time { return now.AddDate(0, 0, -days) }
	clip := func(days int, copied time.Time) (string, int64) {
		x := miss.Clip{Start: ago(days).Unix(), Duration: 9}
		return put(t, c.clips.libraryFile(x), copied), x.Start
	}
	old, _ := clip(40, ago(40))
	recent, _ := clip(5, ago(5))
	late, _ := clip(41, ago(2))
	starred, s := clip(42, ago(42))
	noted, n := clip(43, ago(43))
	other := put(t, filepath.Join(filepath.Dir(old), "holiday.mp4"), ago(99))
	snap := put(t, filepath.Join(c.clips.libraryDir(), "Snapshots", "2020-01-01 10-00-00.000.jpg"), ago(99))
	yes, note := true, " fox "
	if err := c.app.marks.change("1", []int64{s}, func(m *mark) { m.Star = yes }); err != nil {
		t.Fatal(err)
	}
	if err := c.mark(markInput{Starts: []int64{n}, Note: &note}); err != nil {
		t.Fatal(err)
	}
	if c.app.cleanUp(now) != 0 || !exists(old) {
		t.Fatal("deleted something although it is off")
	}
	c.app.pref.KeepDays = 30
	if got := c.app.cleanUp(now); got != 1 || exists(old) {
		t.Fatal(got)
	}
	for _, p := range []string{recent, late, starred, noted, other, snap} {
		if !exists(p) {
			t.Error("deleted", p)
		}
	}
	// The marks survive a restart.
	if m := New(c.app.dir, c.app.cache, "").marks.get("1", n); m.Note != "fox" {
		t.Fatal(m)
	}
}

func TestDeletedCopyIsNotMadeAgain(t *testing.T) {
	c := listed(t)
	var binned []string
	defer func(f func(string) error) { recycle = f }(recycle)
	recycle = func(p string) error { binned = append(binned, p); return os.Remove(p) }
	x := miss.Clip{Start: time.Now().Add(-time.Hour).Unix(), Duration: 9}
	c.clips.card = []miss.Clip{x}
	p := put(t, c.clips.libraryFile(x), time.Now())
	if n, err := c.drop([]int64{x.Start, 5}); err != nil || n != 1 || len(binned) != 1 || binned[0] != p {
		t.Fatal(n, err, binned)
	}
	c.archive(0)
	if c.saver.pending() != 0 {
		t.Fatal("copied again")
	}
}

func TestSilent(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 27, h, m, 0, 0, time.Local) }
	night := Prefs{Quiet: true, QuietFrom: 22 * 60, QuietTo: 7 * 60}
	day := Prefs{Quiet: true, QuietFrom: 8 * 60, QuietTo: 18 * 60}
	for _, c := range []struct {
		p    Prefs
		at   time.Time
		want bool
	}{
		{night, at(23, 0), true}, {night, at(6, 59), true}, {night, at(7, 0), false}, {night, at(21, 59), false},
		{day, at(8, 0), true}, {day, at(18, 0), false}, {Prefs{QuietFrom: 0, QuietTo: 1439}, at(8, 0), false},
		{Prefs{Snooze: at(9, 0).Unix()}, at(8, 59), true}, {Prefs{Snooze: at(9, 0).Unix()}, at(9, 0), false},
		{Prefs{Muted: []string{"1"}}, at(9, 0), true}, {Prefs{Muted: []string{"2"}}, at(9, 0), false},
	} {
		if got := c.p.silent("1", c.at); got != c.want {
			t.Errorf("%+v at %s: %v", c.p, c.at.Format("15:04"), got)
		}
	}
}

func TestMediaStaysInItsFolder(t *testing.T) {
	c := listed(t)
	dir := c.clips.libraryDir()
	put(t, filepath.Join(dir, "Snapshots", "2026-12-25 21-30-05.123.jpg"), time.Now())
	put(t, filepath.Join(dir, "Snapshots", "secret.txt"), time.Now())
	put(t, filepath.Join(dir, "other.jpg"), time.Now())
	h := c.app.Handler("h", "k", nil)
	get := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "h"
		r.Header.Set("X-Access-Key", "k")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	var list []media
	if err := json.Unmarshal(get("/api/media").Body.Bytes(), &list); err != nil || len(list) != 1 {
		t.Fatal(err, list)
	}
	if want := time.Date(2026, 12, 25, 21, 30, 5, 0, time.Local).Unix(); list[0].Time != want {
		t.Fatal(list[0].Time, want)
	}
	if w := get("/api/media/file?did=1&kind=snapshot&name=2026-12-25+21-30-05.123.jpg"); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	for _, name := range []string{"secret.txt", "../other.jpg", `..%5Cother.jpg`, "2026-12-25+21-30-05.123.jpg:x", ""} {
		if w := get("/api/media/file?did=1&kind=snapshot&name=" + name); w.Code == http.StatusOK {
			t.Error("served", name)
		}
	}
	if s := c.app.storage(); s.Cameras[0].Snapshots.Files != 1 || s.Free <= 0 {
		t.Fatalf("%+v", s)
	}
	if !strings.Contains(get("/api/marks").Body.String(), "{}") {
		t.Fatal("marks")
	}
}
