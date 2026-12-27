package app

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// mediaKinds are the folders for what the user captured or made.
var mediaKinds = map[string]struct{ dir, ext string }{
	"snapshot":  {"Snapshots", ".jpg"},
	"recording": {"Recordings", ".mp4"},
	"film":      {"Films", ".mp4"},
}

// media is a snapshot, a recording of the live view, or a film made of clips.
type media struct {
	Did  string `json:"did"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	Time int64  `json:"time"`
}

func (c *Camera) media(kind string) []media {
	k, ok := mediaKinds[kind]
	if !ok {
		return nil
	}
	entries, _ := os.ReadDir(filepath.Join(c.app.folder(c), k.dir))
	var out []media
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.EqualFold(filepath.Ext(e.Name()), k.ext) {
			continue
		}
		i, err := e.Info()
		if err != nil {
			continue
		}
		at := i.ModTime()
		// The name says when it began, in local time.
		if t, err := time.ParseInLocation("2006-01-02 15-04-05.000", strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())), time.Local); err == nil {
			at = t
		}
		out = append(out, media{c.Did, kind, e.Name(), i.Size(), at.Unix()})
	}
	return out
}

// mediaPath finds a file by name. Only files that media lists are accepted, so
// a request cannot reach any other file.
func (c *Camera) mediaPath(kind, name string) (string, error) {
	for _, m := range c.media(kind) {
		if m.Name == name {
			return filepath.Join(c.app.folder(c), mediaKinds[kind].dir, name), nil
		}
	}
	return "", errors.New("this file no longer exists")
}

func (a *App) allMedia() []media {
	out := []media{}
	for _, c := range a.cameras() {
		for kind := range mediaKinds {
			out = append(out, c.media(kind)...)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	return out
}

type usage struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

type cameraUsage struct {
	Did        string `json:"did"`
	Clips      usage  `json:"clips"`
	Snapshots  usage  `json:"snapshots"`
	Recordings usage  `json:"recordings"`
	Films      usage  `json:"films"`
}

type storageView struct {
	Free    int64         `json:"free"` // -1 when unknown
	Cameras []cameraUsage `json:"cameras"`
}

// eachSaved calls f for every clip copied to this PC.
func (c *clipStore) eachSaved(f func(path string, start int64, i fs.FileInfo)) {
	_ = filepath.WalkDir(c.libraryDir(), func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if start, _, ok := parseLibraryName(d.Name()); ok {
			if i, err := d.Info(); err == nil {
				f(p, start, i)
			}
		}
		return nil
	})
}

func (a *App) storage() storageView {
	out := storageView{Free: -1, Cameras: []cameraUsage{}}
	if free := diskFree(a.prefs().Library); free < 1<<62 {
		out.Free = int64(free)
	}
	for _, c := range a.cameras() {
		u := cameraUsage{Did: c.Did}
		c.clips.eachSaved(func(_ string, _ int64, i fs.FileInfo) {
			u.Clips.Files++
			u.Clips.Bytes += i.Size()
		})
		for kind, to := range map[string]*usage{"snapshot": &u.Snapshots, "recording": &u.Recordings, "film": &u.Films} {
			for _, m := range c.media(kind) {
				to.Files++
				to.Bytes += m.Size
			}
		}
		out.Cameras = append(out.Cameras, u)
	}
	return out
}

// keepSince is the time before which copied clips are not kept, or 0.
func (p Prefs) keepSince(now time.Time) int64 {
	if p.KeepDays <= 0 {
		return 0
	}
	return now.AddDate(0, 0, -p.KeepDays).Unix()
}

// cleanUp deletes copied clips the user does not want to keep any longer. A
// clip that was copied late is kept as long as any other from then on. Starred
// clips and ones with a note, snapshots and recordings always stay.
func (a *App) cleanUp(now time.Time) (n int) {
	limit := a.prefs().keepSince(now)
	if limit == 0 {
		return 0
	}
	for _, c := range a.cameras() {
		c.clips.eachSaved(func(path string, start int64, i fs.FileInfo) {
			m := a.marks.get(c.Did, start)
			if start >= limit || i.ModTime().Unix() >= limit || m.Star || m.Note != "" {
				return
			}
			if err := os.Remove(path); err != nil {
				log.Print(err)
				return
			}
			n++
			_ = os.Remove(filepath.Dir(path)) // only works once the day is empty
		})
	}
	if n > 0 {
		log.Printf("deleted %d copied clips from before %s", n, time.Unix(limit, 0).Format("2006-01-02"))
		a.publish("marks", nil)
	}
	return n
}

// tidy cleans up every hour until the program ends.
func (a *App) tidy() {
	for a.sleep(10 * time.Minute) {
		a.cleanUp(time.Now())
		if !a.sleep(50 * time.Minute) {
			return
		}
	}
}
