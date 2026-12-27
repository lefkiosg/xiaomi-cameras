package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"xiaomi-cameras/internal/app"
)

// running is what a copy of the app at the same address says about itself.
type running struct {
	Edition string
	Cameras []struct {
		Name      string
		Recording int64
		Saving    int
	}
	Film struct{ Busy bool }
}

func ask(method, path, key string, out any) error {
	req, err := http.NewRequest(method, "http://"+address+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Access-Key", key)
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// takeOver deals with a copy that runs already. The same edition gets asked
// for a window. The other one is replaced, as both would compete for the
// cameras; then the returned listener is ours. A click on a notification
// (to is not empty) goes to whichever edition runs.
func takeOver(key, to string) (net.Listener, error) {
	var r running
	if err := ask(http.MethodGet, "/api/state", key, &r); err != nil {
		return nil, fmt.Errorf("another program is using %s, which %s needs", address, app.Name)
	}
	if r.Edition == "" {
		r.Edition = "full" // from before there were two
	}
	if r.Edition == app.Edition || to != "" {
		return nil, ask(http.MethodPost, "/api/open?to="+url.QueryEscape(to), key, nil)
	}
	if why := r.busy(); why != "" {
		return nil, fmt.Errorf("the %s version is still running and %s. Wait for that or stop it, then start %s again", r.Edition, why, app.Name)
	}
	if err := ask(http.MethodPost, "/api/quit", key, nil); err != nil {
		return nil, fmt.Errorf("the %s version could not be closed: %w", r.Edition, err)
	}
	for range 80 { // it ends its connections to the cameras first
		time.Sleep(250 * time.Millisecond)
		if ln, err := net.Listen("tcp", address); err == nil {
			return ln, nil
		}
	}
	return nil, fmt.Errorf("the %s version did not close. Quit it with the icon next to the clock", r.Edition)
}

func (r running) busy() string {
	for _, c := range r.Cameras {
		if c.Recording != 0 {
			return "is recording " + c.Name
		}
	}
	for _, c := range r.Cameras {
		if c.Saving > 0 {
			return "is saving clips"
		}
	}
	if r.Film.Busy {
		return "is making a film"
	}
	return ""
}
