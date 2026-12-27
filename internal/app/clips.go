package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"xiaomi-cameras/internal/miss"
	"xiaomi-cameras/internal/store"
)

const (
	clipsFresh   = 45 * time.Second
	maxClipCache = 4 << 30
)

// Clip is a recording on the memory card, on this PC, or both.
type Clip struct {
	Start    int64   `json:"start"`
	Duration int     `json:"duration"`
	OnCard   bool    `json:"card"`
	OnPC     bool    `json:"pc"`
	Kinds    kindSet `json:"kinds"` // what the camera recognised
}

type clipStore struct {
	cam  *Camera
	busy chan struct{} // the memory card answers one request at a time

	mu      sync.Mutex
	card    []miss.Clip
	fetched time.Time
	listing sync.Mutex
	files   sync.Map // start -> *sync.Mutex, one download per clip
}

func (c *clipStore) indexFile() string { return "clips-" + c.cam.Did + ".json" }

func (c *clipStore) load() {
	var v []miss.Clip
	if c.cam.app.cache.LoadJSON(c.indexFile(), &v) == nil {
		c.card = v
	}
}

// unreachable wraps errors from before a camera could be asked anything.
type unreachable struct{ error }

func (e unreachable) Unwrap() error { return e.error }

// session runs f with an open session and the camera's memory card channel.
func (c *clipStore) session(ctx context.Context, f func(*miss.Session, int) error) error {
	select {
	case c.busy <- struct{}{}:
		defer func() { <-c.busy }()
	case <-ctx.Done():
		return ctx.Err()
	}
	l := c.cam.cardLink
	s, release, err := l.acquire(ctx)
	if err != nil {
		return unreachable{err}
	}
	defer release()
	if c.cam.BaseDid != "" && c.cam.channelOf != s { // pairing again may change it
		var m map[string]int
		if m, err = s.Channels(); err == nil {
			ch, ok := m[c.cam.Did]
			if !ok && len(m) > 0 { // the BW300's station lists nothing and has one camera
				c.cam.app.lookAgain()
				return errors.New("the base station does not know this camera any more")
			}
			c.cam.channel, c.cam.channelOf = ch, s
		}
	}
	if err == nil {
		err = f(s, c.cam.channel)
	}
	if errors.Is(err, miss.ErrClosed) && l.refused(s) {
		return unreachable{errBusy}
	}
	if errors.Is(err, miss.ErrNoData) && ctx.Err() == nil {
		l.drop(s) // the session may be dead: the next request opens a new one
	}
	return err
}

// refresh reads the index of the memory card. Clips that appeared since the
// previous reading are returned.
func (c *clipStore) refresh(ctx context.Context, force bool) ([]miss.Clip, error) {
	c.listing.Lock()
	defer c.listing.Unlock()
	c.mu.Lock()
	fresh := time.Since(c.fetched) < clipsFresh && !force
	var newest int64
	if n := len(c.card); n > 0 {
		newest = c.card[n-1].Start
	}
	c.mu.Unlock()
	if fresh {
		return nil, nil
	}
	var list []miss.Clip
	err := c.session(ctx, func(s *miss.Session, ch int) (e error) {
		list, e = s.Clips(ch)
		return e
	})
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.card, c.fetched = list, time.Now()
	c.mu.Unlock()
	_ = c.cam.app.cache.SaveJSON(c.indexFile(), list)
	var added []miss.Clip
	if newest > 0 {
		for _, x := range list {
			if x.Start > newest {
				added = append(added, x)
			}
		}
	}
	if len(added) > 0 {
		c.cam.app.publish("clips", map[string]any{"did": c.cam.Did, "name": c.cam.name(), "count": len(added), "start": added[len(added)-1].Start})
	}
	return added, nil
}

// list merges the memory card index with the clips kept on this PC.
func (c *clipStore) list() []Clip {
	pc := c.library()
	seen, _ := c.cam.detect.all()
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Clip, 0, len(c.card)+len(pc))
	for _, x := range c.card {
		_, saved := pc[x.Start]
		delete(pc, x.Start)
		out = append(out, Clip{x.Start, x.Duration, true, saved, clipKinds(seen, x.Start, x.Duration)})
	}
	for start, d := range pc {
		out = append(out, Clip{start, d, false, true, clipKinds(seen, start, d)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	for i := 1; i < len(out); i++ {
		// A long recording is cut into clips, and only the first is labelled.
		if p := out[i-1]; out[i].Kinds == 0 && out[i].Start <= p.Start+int64(p.Duration)+2 {
			out[i].Kinds = p.Kinds
		}
	}
	return out
}

func (c *clipStore) onCard() []miss.Clip {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]miss.Clip(nil), c.card...)
}

func (c *clipStore) find(start int64) (miss.Clip, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := sort.Search(len(c.card), func(i int) bool { return c.card[i].Start >= start })
	if i < len(c.card) && c.card[i].Start == start {
		return c.card[i], true
	}
	return miss.Clip{}, false
}

func (c *clipStore) libraryDir() string {
	return c.cam.app.folder(c.cam)
}

// libraryFile is e.g. "2026-12-25/2026-12-25 21-30-05 (18s) 1798207709.mp4".
func (c *clipStore) libraryFile(x miss.Clip) string {
	t := time.Unix(x.Start, 0)
	return filepath.Join(c.libraryDir(), t.Format("2006-01-02"),
		fmt.Sprintf("%s (%ds) %d.mp4", t.Format("2006-01-02 15-04-05"), x.Duration, x.Start))
}

func parseLibraryName(name string) (start int64, duration int, ok bool) {
	base, found := strings.CutSuffix(name, ".mp4")
	f := strings.Fields(base)
	if !found || len(f) != 4 || !strings.HasPrefix(f[2], "(") || !strings.HasSuffix(f[2], "s)") {
		return
	}
	start, err1 := strconv.ParseInt(f[3], 10, 64)
	duration, err2 := strconv.Atoi(f[2][1 : len(f[2])-2])
	return start, duration, err1 == nil && err2 == nil
}

func (c *clipStore) library() map[int64]int {
	out := map[int64]int{}
	_ = filepath.WalkDir(c.libraryDir(), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if start, dur, ok := parseLibraryName(d.Name()); ok {
				out[start] = dur
			}
		}
		return nil
	})
	return out
}

func (c *clipStore) savedPath(start int64) string {
	day := time.Unix(start, 0).Format("2006-01-02")
	m, _ := filepath.Glob(filepath.Join(escapeGlob(filepath.Join(c.libraryDir(), day)), fmt.Sprintf("* %d.mp4", start)))
	if len(m) > 0 {
		return m[0]
	}
	return ""
}

// escapeGlob is a no-op on Windows names produced by safeName, which removes
// the wildcard characters; brackets in a user-chosen folder are matched as is.
func escapeGlob(p string) string { return strings.NewReplacer("[", "?", "]", "?").Replace(p) }

func (c *clipStore) lock(start int64) func() {
	m, _ := c.files.LoadOrStore(start, &sync.Mutex{})
	m.(*sync.Mutex).Lock()
	return m.(*sync.Mutex).Unlock
}

func (c *clipStore) thumb(ctx context.Context, start int64) (string, error) {
	path := c.cam.app.cache.Path("thumbs", c.cam.Did, strconv.FormatInt(start, 10)+".jpg")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if _, ok := c.find(start); !ok {
		return "", fs.ErrNotExist
	}
	err := c.session(ctx, func(s *miss.Session, ch int) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		b, err := s.Thumb(ch, start)
		if err != nil {
			return err
		}
		return store.WriteFile(path, b)
	})
	return path, err
}

// video returns a local copy of a clip, downloading it when needed. With keep
// the copy goes to the library, otherwise to a cache that is trimmed.
func (c *clipStore) video(ctx context.Context, start int64, keep bool) (string, error) {
	defer c.lock(start)()
	if p := c.savedPath(start); p != "" {
		return p, nil
	}
	if keep && diskFree(c.cam.app.prefs().Library) < copyReserve {
		return "", errDiskFull
	}
	cached := c.cam.app.cache.Path("clips", c.cam.Did, strconv.FormatInt(start, 10)+".mp4")
	clip, onCard := c.find(start)
	b, err := os.ReadFile(cached)
	if err == nil && !keep {
		now := time.Now()
		_ = os.Chtimes(cached, now, now)
		return cached, nil
	}
	if err != nil {
		if !onCard {
			return "", fs.ErrNotExist
		}
		if time.Now().Unix() < start+int64(clip.Duration)+5 {
			return "", errors.New("this clip is still being recorded")
		}
		lastPct := -1
		err = c.session(ctx, func(s *miss.Session, ch int) (e error) {
			b, e = s.Video(ch, start, func(done, total int) {
				if pct := done * 100 / max(total, 1); pct/5 != lastPct/5 || lastPct < 0 {
					lastPct = pct
					c.cam.app.publish("progress", map[string]any{"did": c.cam.Did, "start": start, "percent": pct})
				}
			})
			return e
		})
		if err != nil {
			return "", err
		}
		if len(b) < 12 || string(b[4:8]) != "ftyp" {
			return "", errors.New("the memory card returned a damaged clip")
		}
	}
	if keep {
		path := c.libraryFile(clip)
		if err = store.WriteFile(path, b); err != nil {
			return "", err
		}
		_ = os.Remove(cached)
		c.cam.app.publish("saved", map[string]any{"did": c.cam.Did, "start": start})
		return path, nil
	}
	if err = store.WriteFile(cached, b); err != nil {
		return "", err
	}
	go trimCache(c.cam.app.cache.Path("clips"), maxClipCache)
	return cached, nil
}

// trimCache removes the least recently watched files until dir fits limit.
func trimCache(dir string, limit int64) {
	type file struct {
		path string
		size int64
		mod  time.Time
	}
	var all []file
	var total int64
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if i, e := d.Info(); e == nil {
				all = append(all, file{p, i.Size(), i.ModTime()})
				total += i.Size()
			}
		}
		return nil
	})
	sort.Slice(all, func(i, j int) bool { return all[i].mod.Before(all[j].mod) })
	for _, f := range all {
		if total <= limit {
			return
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
}

// safeName makes a camera name usable as a Windows folder name.
func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, s)
	if s = strings.Trim(s, " ."); s == "" {
		s = "Camera"
	}
	return s
}
