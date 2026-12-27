package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"xiaomi-cameras/internal/app"
)

func TestTakeOver(t *testing.T) {
	other := map[string]string{"full": "light", "light": "full"}[app.Edition]
	for name, c := range map[string]struct {
		state, to, want string // what gets called last
		fails           string
	}{
		"same edition": {`{"edition":"` + app.Edition + `"}`, "", "/api/open?to=", ""},
		"notification": {`{"edition":"` + other + `"}`, "live/1", "/api/open?to=live%2F1", ""},
		"recording":    {`{"edition":"` + other + `","cameras":[{"name":"Gate","saving":1},{"name":"Yard","recording":5}]}`, "", "/api/state", "is recording Yard"},
		"saving":       {`{"edition":"` + other + `","cameras":[{"name":"Gate","saving":1}]}`, "", "/api/state", "is saving clips"},
		"idle":         {`{"edition":"` + other + `","cameras":[{"name":"Gate"}]}`, "", "/api/quit", ""},
	} {
		var last string
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			last = r.URL.RequestURI()
			_, _ = w.Write([]byte(c.state))
			if last == "/api/quit" {
				go srv.Close()
			}
		}))
		address = strings.TrimPrefix(srv.URL, "http://")
		ln, err := takeOver("k", c.to)
		if last != c.want || (ln != nil) != (name == "idle") || c.fails == "" && err != nil || c.fails != "" && (err == nil || !strings.Contains(err.Error(), c.fails)) {
			t.Errorf("%s: %s %v %v", name, last, ln, err)
		}
		if ln != nil {
			_ = ln.Close()
		} else {
			srv.Close()
		}
	}
}
