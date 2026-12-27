package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const maxFilmClips = 1000

// filmPart is a clip, or a file in the library when Kind is set.
type filmPart struct {
	Did   string
	Start int64
	Kind  string
	Name  string
	From  float64 // seconds; To 0 means the end
	To    float64
}

// filmMaker makes one film at a time.
type filmMaker struct {
	app    *App
	mu     sync.Mutex
	cancel context.CancelFunc
	done   int
	total  int
}

type filmState struct {
	Busy  bool `json:"busy"`
	Done  int  `json:"done"`
	Total int  `json:"total"`
}

func (m *filmMaker) state() filmState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return filmState{m.cancel != nil, m.done, m.total}
}

func (m *filmMaker) stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
	}
}

func (m *filmMaker) start(parts []filmPart) error {
	if len(parts) == 0 || len(parts) > maxFilmClips {
		return fmt.Errorf("choose between 1 and %d clips", maxFilmClips)
	}
	for _, p := range parts {
		if m.app.camera(p.Did) == nil {
			return errors.New("unknown camera")
		}
		if !(p.From >= 0 && p.To >= 0 && p.From < 1e6 && p.To < 1e6) {
			return errors.New("choose a start and an end within the clip")
		}
	}
	if diskFree(m.app.prefs().Library) < copyReserve {
		return errDiskFull
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		return errors.New("another film is being made. Wait for it or cancel it")
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel, m.done, m.total = cancel, 0, len(parts)
	go func() {
		defer keepAwake()()
		made, skipped, err := m.make(ctx, parts)
		if ctx.Err() != nil {
			err = nil
		}
		cancelled := ctx.Err() != nil
		cancel()
		m.mu.Lock()
		m.cancel = nil
		m.mu.Unlock()
		out := map[string]any{"finished": true, "films": made, "skipped": skipped, "cancelled": cancelled}
		if err != nil {
			log.Printf("film: %v", err)
			out["error"] = err.Error()
		}
		m.app.publish("film", out)
	}()
	return nil
}

// make joins the parts. Cameras that record in different formats get a film
// each, because players cannot change the format on the way.
func (m *filmMaker) make(ctx context.Context, parts []filmPart) (made []media, skipped int, err error) {
	made = []media{}
	type open struct {
		*film
		cam *Camera
	}
	var films []open
	defer func() {
		if err != nil || ctx.Err() != nil {
			for _, f := range films {
				f.abort()
			}
		}
	}()
	for _, p := range parts {
		c := m.app.camera(p.Did)
		if c == nil {
			return nil, skipped, errors.New("a camera was removed")
		}
		var path string
		if p.Kind != "" {
			path, err = c.mediaPath(p.Kind, p.Name)
		} else {
			path, err = c.clips.video(ctx, p.Start, false)
		}
		if ctx.Err() != nil {
			return nil, skipped, ctx.Err()
		}
		var b []byte
		if err == nil {
			b, err = os.ReadFile(path)
		}
		if err == nil {
			if diskFree(m.app.prefs().Library) < copyReserve {
				return nil, skipped, errDiskFull
			}
			err = errOtherFormat
			for _, f := range films {
				if err = f.add(b, p.From, p.To); !errors.Is(err, errOtherFormat) {
					break
				}
			}
			if errors.Is(err, errOtherFormat) {
				var f *film
				name := time.Now().Format("2006-01-02 15-04-05.000") + ".mp4"
				if f, err = createFilm(filepath.Join(m.app.folder(c), mediaKinds["film"].dir, name)); err != nil {
					return nil, skipped, err
				}
				if err = f.add(b, p.From, p.To); err != nil {
					f.abort()
				} else {
					films = append(films, open{f, c})
				}
				time.Sleep(2 * time.Millisecond) // the names have milliseconds
			}
		}
		if err != nil {
			if len(parts) == 1 || errors.Is(err, errFilmWrite) {
				return nil, 1, err
			}
			log.Printf("film: %s, clip %d left out: %v", p.Did, p.Start, err)
			skipped++
			err = nil
		}
		m.mu.Lock()
		m.done++
		m.mu.Unlock()
		m.app.publish("film", m.state())
	}
	if len(films) == 0 {
		return nil, skipped, errors.New("none of the clips could be read")
	}
	for i, f := range films {
		if e := f.close(); e != nil {
			for _, rest := range films[i+1:] {
				rest.abort()
			}
			films = nil // those before are finished
			return made, skipped, e
		}
		made = append(made, media{Did: f.cam.Did, Kind: "film", Name: filepath.Base(f.path), Time: time.Now().Unix()})
	}
	films = nil
	return made, skipped, nil
}
