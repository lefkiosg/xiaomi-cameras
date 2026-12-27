package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEdition(t *testing.T) {
	c := listed(t)
	a := New(c.app.dir, c.app.cache, t.TempDir())
	c.model = &model{}
	a.cams = []*Camera{c}
	if (a.search != nil) != full || a.state()["edition"] != Edition {
		t.Fatal("wrong edition")
	}
	h := a.Handler("x", "k", func(string) {})
	for path, both := range map[string]bool{"/api/state": true, "/api/marks": true, "/api/media": true, "/api/rules": false, "/api/search?q=": false} {
		r := httptest.NewRequest(http.MethodGet, "http://x"+path, nil)
		r.Header.Set("X-Access-Key", "k")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if there := w.Code != http.StatusNotFound; there != (both || full) {
			t.Error(path, w.Code)
		}
	}
	if !strings.HasPrefix(a.trayMenu(nil)[0].name, "Open "+Name) {
		t.Error("tray")
	}
}

// Rules of the full edition rest in the light one, but a light that one of
// them switched on still goes off.
func TestEditionRules(t *testing.T) {
	c := listed(t)
	a := c.app
	r := newRuler(a)
	a.rules = r
	if err := r.save([]rule{{ID: "a", Name: "A", On: true, Then: []ruleAction{{Do: "alert"}}}}); err != nil {
		t.Fatal(err)
	}
	if r.active() != full {
		t.Fatal(r.active())
	}
	off := false
	r.set = func(_ *Camera, on bool) error { off = !on; return nil }
	r.timed = []timed{{Did: "1", Do: "light", Until: time.Now().Unix() - 1}}
	if !r.active() {
		t.Fatal("would end before the light is off")
	}
	if r.end(false); !off {
		t.Fatal("the light stays on")
	}
}
