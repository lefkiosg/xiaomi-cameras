package app

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	recordPart    = 15 * time.Minute // a crash or power cut loses at most this much
	recordReserve = 1 << 30          // bytes to leave free on the disk
	copyReserve   = 2 << 30          // the same when copying clips
)

var errDiskFull = errors.New("the disk is almost full")

// recorder saves live video to the library, in files of recordPart each.
type recorder struct {
	cam   *Camera
	mu    sync.Mutex
	start time.Time
	stop  chan struct{} // nil when not recording
	done  chan recorded
}

type recorded struct {
	path string // the file, or the folder when there are several
	err  error
}

func (r *recorder) active() bool { return r.since() != 0 }

func (r *recorder) since() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stop == nil {
		return 0
	}
	return r.start.Unix()
}

func (c *Camera) startRecording() error {
	r := &c.rec
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stop != nil {
		return errors.New("already recording")
	}
	dir := filepath.Join(c.app.folder(c), "Recordings")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if diskFree(dir) < recordReserve {
		return errDiskFull
	}
	w := &partWriter{dir: dir, every: recordPart}
	if err := w.next(); err != nil {
		return err
	}
	stop, done := make(chan struct{}), make(chan recorded, 1)
	r.start, r.stop, r.done = time.Now(), stop, done
	v := c.live.join()
	go func() {
		defer keepAwake()()
		defer c.live.leave(v)
		err := c.record(v, w, stop)
		if e := w.close(); err == nil {
			err = e
		}
		done <- recorded{w.path(), err}
		select {
		case <-stop:
		default: // it ended by itself: nobody is waiting for the result
			r.ended(stop)
		}
	}()
	return nil
}

// record copies frames until it is stopped or cannot go on.
func (c *Camera) record(v *viewer, w *partWriter, stop <-chan struct{}) error {
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		select {
		case f := <-v.frames:
			if err := w.push(f); err != nil {
				return err
			}
		case s := <-v.state:
			if why, failed := strings.CutPrefix(s, "failed: "); failed {
				return errors.New(why)
			}
		case <-tick.C:
			if diskFree(w.dir) < recordReserve {
				return errDiskFull
			}
		case <-stop:
			return nil
		}
	}
}

// ended cleans up after a recording that stopped by itself and tells the user.
func (r *recorder) ended(stop chan struct{}) {
	r.mu.Lock()
	if r.stop != stop { // stopped by the user at the same moment
		r.mu.Unlock()
		return
	}
	out := <-r.done
	r.stop = nil
	r.mu.Unlock()
	c := r.cam
	log.Printf("%s: recording ended: %v", c.Did, out.err)
	c.app.publish("recording", map[string]any{"did": c.Did, "error": out.err.Error()})
	c.app.alert("Recording stopped at "+c.name(), sentence(out.err), "live")
}

func sentence(err error) string {
	s := err.Error()
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

func (c *Camera) stopRecording() (string, error) {
	r := &c.rec
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stop == nil {
		return "", errors.New("not recording")
	}
	close(r.stop)
	out := <-r.done
	r.stop = nil
	return out.path, out.err
}

// partWriter starts a new file at the first keyframe after a while. A video
// file is only playable once it is finished.
type partWriter struct {
	dir   string
	every time.Duration
	f     *mp4File
	began time.Time
	files []string
}

func (w *partWriter) next() (err error) {
	w.began = time.Now()
	base := filepath.Join(w.dir, w.began.Format("2006-01-02 15-04-05.000"))
	if w.f, err = createMP4(base + ".mp4"); err == nil {
		w.files = append(w.files, w.f.path)
	}
	return err
}

func (w *partWriter) push(f frame) error {
	if f.key && w.f.video != nil && time.Since(w.began) >= w.every {
		if err := w.close(); err != nil {
			return err
		}
		if err := w.next(); err != nil {
			return err
		}
	}
	return w.f.push(f)
}

func (w *partWriter) close() error {
	if w.f == nil {
		return nil
	}
	f := w.f
	w.f = nil
	return f.close()
}

func (w *partWriter) path() string {
	if len(w.files) == 1 {
		return w.files[0]
	}
	return w.dir
}
