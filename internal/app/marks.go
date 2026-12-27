package app

import (
	"errors"
	"log"
	"maps"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

const maxNote = 500 // characters

// mark is what the user noted about a clip.
type mark struct {
	Star bool   `json:"star,omitempty"`
	Note string `json:"note,omitempty"`
	// Dropped: the user deleted the copy on this PC, so it is not made again
	// automatically while the clip is still on the memory card.
	Dropped bool `json:"dropped,omitempty"`
}

// marks are kept by "did/start", also for clips the memory card has lost.
type marks struct {
	app    *App
	mu     sync.Mutex
	loaded bool
	all    map[string]mark
}

func markKey(did string, start int64) string { return did + "/" + strconv.FormatInt(start, 10) }

// load reads the file once. Callers hold mu.
func (m *marks) load() {
	if m.loaded {
		return
	}
	m.loaded = true
	if err := m.app.dir.LoadJSON("marks.json", &m.all); err != nil || m.all == nil {
		m.all = map[string]mark{}
	}
}

func (m *marks) get(did string, start int64) mark {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	return m.all[markKey(did, start)]
}

func (m *marks) copy() map[string]mark {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	return maps.Clone(m.all)
}

// change edits the marks of several clips and stores them once.
func (m *marks) change(did string, starts []int64, f func(*mark)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	next := maps.Clone(m.all)
	for _, s := range starts {
		x := next[markKey(did, s)]
		f(&x)
		if x == (mark{}) {
			delete(next, markKey(did, s))
		} else {
			next[markKey(did, s)] = x
		}
	}
	if maps.Equal(next, m.all) {
		return nil
	}
	if err := m.app.dir.SaveJSON("marks.json", next); err != nil {
		return err
	}
	m.all = next
	return nil
}

type markInput struct {
	Starts []int64
	Star   *bool
	Note   *string
}

// mark stars clips or notes something about them. A starred clip is also
// copied to this PC, because the memory card overwrites old clips.
func (c *Camera) mark(in markInput) error {
	if in.Note != nil {
		*in.Note = strings.TrimSpace(*in.Note)
		if utf8.RuneCountInString(*in.Note) > maxNote {
			return errors.New("the note is too long")
		}
	}
	err := c.app.marks.change(c.Did, in.Starts, func(m *mark) {
		if in.Star != nil {
			if m.Star = *in.Star; m.Star {
				m.Dropped = false
			}
		}
		if in.Note != nil {
			m.Note = *in.Note
		}
	})
	if err != nil {
		return err
	}
	if in.Star != nil && *in.Star {
		c.save(in.Starts)
	}
	c.app.publish("marks", nil)
	return nil
}

// save copies clips to the library because the user asked for it.
func (c *Camera) save(starts []int64) {
	if err := c.app.marks.change(c.Did, starts, func(m *mark) { m.Dropped = false }); err != nil {
		log.Print(err)
	}
	saved := c.clips.library()
	var want []int64
	for _, s := range starts {
		if _, have := saved[s]; !have {
			want = append(want, s)
		}
	}
	c.saver.add(want)
}

// drop moves the copies of clips on this PC to the recycle bin. The memory
// card is not touched.
func (c *Camera) drop(starts []int64) (int, error) {
	n := 0
	for _, s := range starts {
		path := c.clips.savedPath(s)
		if path == "" {
			continue
		}
		// First, or the next look at the memory card could copy it again.
		if err := c.app.marks.change(c.Did, []int64{s}, func(m *mark) { m.Dropped, m.Star = true, false }); err != nil {
			return n, err
		}
		if err := recycle(path); err != nil {
			return n, err
		}
		n++
	}
	c.app.publish("marks", nil)
	return n, nil
}
