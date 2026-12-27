package app

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/gorilla/websocket"

	"xiaomi-cameras/internal/micloud"
	"xiaomi-cameras/internal/store"
	"xiaomi-cameras/web"
)

const cookieName = "xc_key"

// AccessKey returns the secret that lets a browser window use the local
// server. Only this Windows user can read the file it is kept in.
func (a *App) AccessKey() (string, error) {
	path := a.dir.Path("access.key")
	if b, err := os.ReadFile(path); err == nil && len(b) == 64 {
		return string(b), nil
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	key := hex.EncodeToString(b)
	return key, store.WriteFile(path, []byte(key))
}

// Handler serves the interface on host ("127.0.0.1:port") to windows that hold
// the access key. openWindow brings up another window, at a
// place such as "clips/<did>/<time>" or "".
func (a *App) Handler(host, key string, openWindow func(to string)) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(web.Files))
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { reply(w, a.state(), nil) })
	mux.HandleFunc("GET /api/events", a.serveEvents)
	mux.HandleFunc("GET /api/live", a.serveLive)
	mux.HandleFunc("GET /api/clips", a.serveClips)
	mux.HandleFunc("GET /api/thumb", a.serveThumb)
	mux.HandleFunc("GET /api/clip", a.serveClip)
	mux.HandleFunc("GET /api/controls", a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		v, err := c.controls()
		reply(w, v, err)
	}))
	mux.HandleFunc("POST /api/controls", a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		var in struct {
			Key   string
			Value any
		}
		if !read(w, r, &in) {
			return
		}
		err := c.setControl(in.Key, in.Value)
		reply(w, nil, err)
		if err == nil {
			go a.refreshStatus()
		}
	}))
	mux.HandleFunc("GET /api/power", a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		reply(w, c.power.view(), nil)
	}))
	mux.HandleFunc("GET /api/detections", a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		list, failed := c.detect.all()
		markUnusual(list, 0)
		reply(w, map[string]any{"list": list, "error": failed}, nil)
	}))
	mux.HandleFunc("POST /api/testalert", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, a.toast(Name, "Notifications work.", "live"))
	})
	mux.HandleFunc("POST /api/power", func(w http.ResponseWriter, r *http.Request) {
		a.collectAll()
		reply(w, nil, nil)
	})
	mux.HandleFunc("POST /api/record", a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		var in struct{ On bool }
		if !read(w, r, &in) {
			return
		}
		if in.On {
			reply(w, nil, c.startRecording())
		} else {
			path, err := c.stopRecording()
			reply(w, map[string]string{"path": path}, err)
		}
		a.publish("state", nil)
	}))
	mux.HandleFunc("POST /api/snapshot", a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<20))
		var path string
		if err == nil {
			path, err = a.saveSnapshot(c, b)
		}
		reply(w, map[string]string{"path": path}, err)
	}))
	mux.HandleFunc("POST /api/save", a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		var in struct {
			Starts []int64
			Cancel bool
		}
		if !read(w, r, &in) {
			return
		}
		if in.Cancel {
			c.saver.clear()
		} else {
			c.save(in.Starts)
		}
		reply(w, map[string]int{"left": c.saver.pending()}, nil)
		a.publish("state", nil)
	}))
	mux.HandleFunc("GET /api/marks", func(w http.ResponseWriter, r *http.Request) { reply(w, a.marks.copy(), nil) })
	mux.HandleFunc("POST /api/mark", a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		var in markInput
		if read(w, r, &in) {
			reply(w, nil, c.mark(in))
		}
	}))
	mux.HandleFunc("POST /api/drop", a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		var in struct{ Starts []int64 }
		if read(w, r, &in) {
			n, err := c.drop(in.Starts)
			reply(w, map[string]int{"count": n}, err)
		}
	}))
	mux.HandleFunc("GET /api/storage", func(w http.ResponseWriter, r *http.Request) { reply(w, a.storage(), nil) })
	mux.HandleFunc("GET /api/media", func(w http.ResponseWriter, r *http.Request) { reply(w, a.allMedia(), nil) })
	mux.HandleFunc("GET /api/media/file", a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		path, err := c.mediaPath(r.URL.Query().Get("kind"), r.URL.Query().Get("name"))
		if err != nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		sendFile(w, r, path, nil)
	}))
	mux.HandleFunc("POST /api/media/delete", a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		var in struct{ Kind, Name string }
		if !read(w, r, &in) {
			return
		}
		path, err := c.mediaPath(in.Kind, in.Name)
		if err == nil {
			err = recycle(path)
		}
		reply(w, nil, err)
	}))
	mux.HandleFunc("POST /api/reveal", a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		var in struct {
			Kind, Name string
			Start      int64
		}
		if !read(w, r, &in) {
			return
		}
		var path string
		var err error
		if in.Kind != "" {
			path, err = c.mediaPath(in.Kind, in.Name)
		} else if path = c.clips.savedPath(in.Start); path == "" {
			err = errors.New("this clip is not saved on this computer")
		}
		if err == nil {
			err = reveal(path)
		}
		reply(w, nil, err)
	}))
	mux.HandleFunc("POST /api/folder", func(w http.ResponseWriter, r *http.Request) {
		dir := a.prefs().Library
		if c := a.camera(r.URL.Query().Get("did")); c != nil {
			dir = a.folder(c)
		}
		err := os.MkdirAll(dir, 0o700)
		if err == nil {
			err = exec.Command("explorer.exe", dir).Start()
		}
		reply(w, nil, err)
	})
	mux.HandleFunc("POST /api/prefs", func(w http.ResponseWriter, r *http.Request) {
		p := a.prefs()
		addresses := p.Addresses
		p.Addresses = nil // decoding would only add to the old ones
		if read(w, r, &p) {
			if p.Addresses == nil {
				p.Addresses = addresses
			}
			reply(w, nil, a.setPrefs(p))
		}
	})
	mux.HandleFunc("POST /api/refresh", func(w http.ResponseWriter, r *http.Request) {
		found, err := a.findCameras()
		reply(w, found, err)
	})
	mux.HandleFunc("POST /api/login", a.serveLogin)
	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		a.finding.Lock()
		defer a.finding.Unlock()
		cams := a.cameras()
		err := a.acc.logout()
		a.mu.Lock()
		a.cams, a.status, a.listErr = nil, map[string]*Status{}, ""
		a.mu.Unlock()
		a.retire(cams)
		reply(w, nil, err)
		a.publish("state", nil)
	})
	mux.HandleFunc("POST /api/open", func(w http.ResponseWriter, r *http.Request) {
		a.Go(r.URL.Query().Get("to"), openWindow)
		reply(w, nil, nil)
	})
	mux.HandleFunc("POST /api/quit", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil, nil)
		go func() {
			time.Sleep(200 * time.Millisecond)
			a.Quit()
		}()
	})
	if full {
		a.fullRoutes(mux)
	}
	return guard(host, key, mux)
}

// fullRoutes adds what the light edition does not have.
func (a *App) fullRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var kind kindSet
		if i := slices.Index(kindNames, q.Get("kind")); i >= 0 {
			kind = 1 << i
		}
		out, err := a.search.find(q.Get("q"), q.Get("did"), kind)
		reply(w, out, err)
	})
	mux.HandleFunc("POST /api/search", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if !read(w, r, &in) {
			return
		}
		if in.On {
			reply(w, nil, a.search.setup())
			return
		}
		reply(w, nil, a.search.remove())
	})
	mux.HandleFunc("GET /api/rules", func(w http.ResponseWriter, r *http.Request) {
		list, last := a.rules.all()
		reply(w, map[string]any{"rules": list, "last": last}, nil)
	})
	mux.HandleFunc("POST /api/rules", func(w http.ResponseWriter, r *http.Request) {
		list := []rule{}
		if read(w, r, &list) {
			reply(w, nil, a.rules.save(list))
		}
	})
	mux.HandleFunc("POST /api/film", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Parts  []filmPart
			Cancel bool
		}
		if !read(w, r, &in) {
			return
		}
		if in.Cancel {
			a.films.stop()
			reply(w, nil, nil)
			return
		}
		reply(w, nil, a.films.start(in.Parts))
	})
}

// guard keeps other web sites, computers and users away from the cameras.
func guard(host, key string, next http.Handler) http.Handler {
	same := func(s string) bool { return subtle.ConstantTimeCompare([]byte(s), []byte(key)) == 1 }
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		origin, site := r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site")
		if r.Host != host || origin != "" && origin != "http://"+host || site == "cross-site" || site == "same-site" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/open" && r.Method == http.MethodGet {
			if !same(r.URL.Query().Get("key")) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: key, Path: "/", HttpOnly: true,
				SameSite: http.SameSiteStrictMode, MaxAge: 400 * 24 * 3600})
			to := "/"
			if x := r.URL.Query().Get("to"); goodTarget(x) {
				to += "#" + x
			}
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
		c, err := r.Cookie(cookieName)
		if (err != nil || !same(c.Value)) && !same(r.Header.Get("X-Access-Key")) {
			http.Error(w, "Open this page by starting Xiaomi Cameras.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Go follows a link from a notification: to a place in a window, or to a pause.
func (a *App) Go(to string, openWindow func(to string)) {
	if to == PauseHour {
		a.pause(time.Hour)
		return
	}
	openWindow(to)
}

// goodTarget accepts the places a notification may lead to.
func goodTarget(s string) bool { return targets.MatchString(s) }

var targets = regexp.MustCompile(`^(live|live/\d+|pause/60|clips/\d+/\d+|power/\d+)$`)

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		v = map[string]string{"error": err.Error()}
	} else if v == nil {
		v = map[string]bool{"ok": true}
	}
	_ = json.NewEncoder(w).Encode(v)
}

func read(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(v); err != nil {
		http.Error(w, `{"error":"bad request"}`, http.StatusBadRequest)
		return false
	}
	return true
}

func (a *App) withCamera(f func(http.ResponseWriter, *http.Request, *Camera)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := a.camera(r.URL.Query().Get("did"))
		if c == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"unknown camera"}`))
			return
		}
		f(w, r, c)
	}
}

func (a *App) serveLogin(w http.ResponseWriter, r *http.Request) {
	var in loginInput
	if !read(w, r, &in) {
		return
	}
	err := a.acc.login(in)
	var step *micloud.LoginError
	if errors.As(err, &step) {
		out := map[string]string{"verify": step.VerifyPhone + step.VerifyEmail}
		if len(step.Captcha) > 0 {
			out = map[string]string{"captcha": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(step.Captcha)}
		}
		reply(w, out, nil)
		return
	}
	reply(w, nil, err)
	if err == nil {
		go func() {
			a.refreshCameras()
			a.collectAll()
		}()
	}
}

func (a *App) serveEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no streaming", http.StatusInternalServerError)
		return
	}
	ch, cancel := a.subscribe()
	defer cancel()
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, "retry: 2000\n\n")
	fl.Flush()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case e := <-ch:
			b, _ := json.Marshal(e)
			fmt.Fprintf(w, "data: %s\n\n", b)
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
		case <-r.Context().Done():
			return
		case <-a.quit:
			fmt.Fprint(w, "data: {\"type\":\"quit\"}\n\n")
			fl.Flush()
			return
		}
		fl.Flush()
	}
}

func (a *App) serveClips(w http.ResponseWriter, r *http.Request) {
	a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		out := map[string]any{}
		if r.URL.Query().Get("cached") == "" {
			if _, err := c.clips.refresh(r.Context(), r.URL.Query().Get("force") != ""); err != nil {
				out["error"] = err.Error()
			}
		}
		out["clips"] = c.clips.list()
		reply(w, out, nil)
	})(w, r)
}

func clipStart(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
	return n
}

func (a *App) serveThumb(w http.ResponseWriter, r *http.Request) {
	a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		path, err := c.clips.thumb(r.Context(), clipStart(r))
		sendFile(w, r, path, err)
	})(w, r)
}

func (a *App) serveClip(w http.ResponseWriter, r *http.Request) {
	a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		// The download goes on when the player closes, so it is not wasted.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Minute)
		defer cancel()
		path, err := c.clips.video(ctx, clipStart(r), false)
		sendFile(w, r, path, err)
	})(w, r)
}

func sendFile(w http.ResponseWriter, r *http.Request, path string, err error) {
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = errors.New("this clip is no longer on the memory card")
		}
		reply(w, nil, err)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, path)
}

// serveLive streams fragmented MP4 over a WebSocket. Text messages carry the
// connection state and the format; binary messages carry media.
func (a *App) serveLive(w http.ResponseWriter, r *http.Request) {
	a.withCamera(func(w http.ResponseWriter, r *http.Request, c *Camera) {
		up := websocket.Upgrader{WriteBufferSize: 64 << 10} // the default origin check applies too
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		notes := make(chan any, 8)
		go c.liveInput(ctx, cancel, ws, notes)

		v := c.live.join()
		defer c.live.leave(v)
		send := func(kind int, b []byte) error {
			_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
			return ws.WriteMessage(kind, b)
		}
		text := func(v any) error {
			b, _ := json.Marshal(v)
			return send(websocket.TextMessage, b)
		}
		mux := &fmp4{
			out: func(mime string, init []byte) error {
				if err := text(map[string]string{"mime": mime}); err != nil {
					return err
				}
				return send(websocket.BinaryMessage, init)
			},
			seg: func(b []byte) error { return send(websocket.BinaryMessage, b) },
		}
		ping := time.NewTicker(10 * time.Second)
		defer ping.Stop()
		for err == nil {
			select {
			case f := <-v.frames:
				err = mux.push(f)
			case s := <-v.state:
				err = text(map[string]string{"state": s})
			case n := <-notes:
				err = text(n)
			case <-ping.C:
				err = send(websocket.PingMessage, nil)
			case <-ctx.Done():
				return
			case <-c.gone: // the page connects again, to the camera as it is now
				return
			case <-a.quit:
				return
			}
		}
	})(w, r)
}

// liveInput handles quality changes and talkback from the browser.
func (c *Camera) liveInput(ctx context.Context, cancel func(), ws *websocket.Conn, notes chan<- any) {
	defer cancel()
	var speak func([]byte) error
	defer func() {
		if speak != nil {
			c.live.endTalk()
		}
	}()
	ws.SetReadLimit(64 << 10)
	note := func(v any) {
		select {
		case notes <- v:
		default:
		}
	}
	for {
		kind, b, err := ws.ReadMessage()
		if err != nil {
			return
		}
		if kind == websocket.BinaryMessage {
			if speak != nil && len(b) == 320 {
				if err = speak(b); err != nil {
					log.Printf("%s: talkback: %v", c.Did, err)
				}
			}
			continue
		}
		var in struct {
			Quality *int
			Talk    *bool
		}
		if json.Unmarshal(b, &in) != nil {
			continue
		}
		if in.Quality != nil && *in.Quality >= 0 && *in.Quality <= 3 {
			if err = c.live.setQuality(*in.Quality); err != nil {
				log.Printf("%s: quality: %v", c.Did, err)
			}
		}
		if in.Talk != nil {
			if speak != nil {
				c.live.endTalk()
				speak = nil
			}
			out := map[string]any{"talk": *in.Talk}
			if *in.Talk {
				if speak, err = c.live.talk(ctx); err != nil {
					out = map[string]any{"talk": false, "error": err.Error()}
				}
			}
			note(out)
		}
	}
}
