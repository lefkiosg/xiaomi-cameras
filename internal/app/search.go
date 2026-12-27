package app

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"xiaomi-cameras/internal/store"
	"xiaomi-cameras/internal/vision"
)

const (
	indexEvery    = time.Minute
	maxThumbCache = 1 << 30
	searchShows   = 60
	modelIdle     = 5 * time.Minute

	modelSource = "https://huggingface.co/Xenova/siglip-base-patch16-224/resolve/4649052661e53c7000355844105f8a1792088239/"
	runtimeZip  = "onnxruntime-win-x64-1.32.0.zip"
)

type download struct {
	name, url, sum string
	size           int64
}

// The versions are pinned: a file with any other content is refused.
var downloads = []download{
	{runtimeZip, "https://github.com/microsoft/onnxruntime/releases/download/v1.32.0/" + runtimeZip,
		"aaa1d04fcf86bd31e84b90bc0cbde80e632bd0720dcc5d8ba05c4fe45c09d127", 96945131},
	{vision.PictureFile, modelSource + "onnx/vision_model_quantized.onnx",
		"ef14a954f3d57e1806666432bd9785004c1dc27100aa260eee0cb0f10a5de058", 99499129},
	{vision.TextFile, modelSource + "onnx/text_model_quantized.onnx",
		"ad0329b1f35acc66d8953ff2559ce358da8eb0a7011794cf951523d63a4dbce2", 111475220},
	{vision.TokenizerFile, modelSource + "tokenizer.json",
		"4a17c975210be5ab4c36b47d8dae4eefb866dbfb1e676e394aad85dc30a3ae08", 2398744},
}

// searcher finds clips by what their preview picture shows. Pictures and
// searches never leave this computer.
type searcher struct {
	app   *App
	model *vision.Model
	wake  chan struct{}

	check func() error // of the C++ runtime

	mu       sync.Mutex
	percent  int // of the download, -1 when none is running
	err      string
	idle     *time.Timer
	lastSent time.Time
}

type searchState struct {
	Ready   bool   `json:"ready"`
	Percent int    `json:"percent"` // -1: no download
	Indexed int    `json:"indexed"`
	Total   int    `json:"total"`
	Size    int64  `json:"size"` // of the download
	Old     bool   `json:"old"`  // the C++ runtime of this PC is too old
	Error   string `json:"error,omitempty"`
}

func newSearcher(a *App) *searcher {
	dir := a.cache.Path("search", "model")
	return &searcher{app: a, percent: -1, wake: make(chan struct{}, 1), model: &vision.Model{Dir: dir, Threads: 4},
		check: func() error { return vision.CheckRuntime(dir) }}
}

func (s *searcher) installed() bool {
	for _, name := range []string{vision.RuntimeFile, vision.PictureFile, vision.TextFile, vision.TokenizerFile} {
		if _, err := os.Stat(filepath.Join(s.model.Dir, name)); err != nil {
			return false
		}
	}
	return true
}

func (s *searcher) state() searchState {
	s.mu.Lock()
	out := searchState{Percent: s.percent, Error: s.err}
	s.mu.Unlock()
	for _, d := range downloads {
		out.Size += d.size
	}
	out.Old = s.check() != nil
	if out.Ready = s.app.prefs().Search && s.installed() && !out.Old; !out.Ready {
		return out
	}
	for _, c := range s.app.cameras() {
		have := c.vectors.starts()
		for _, x := range c.clips.onCard() {
			out.Total++
			if have[x.Start] {
				out.Indexed++
			}
		}
	}
	return out
}

func (s *searcher) publish(now bool) {
	s.mu.Lock()
	skip := !now && time.Since(s.lastSent) < 2*time.Second
	if !skip {
		s.lastSent = time.Now()
	}
	s.mu.Unlock()
	if !skip {
		s.app.publish("search", s.state())
	}
}

// setup downloads what is missing and turns the search on.
func (s *searcher) setup() error {
	if err := s.check(); err != nil { // before a large download
		s.publish(true)
		return err
	}
	s.mu.Lock()
	if s.percent >= 0 {
		s.mu.Unlock()
		return nil
	}
	s.percent, s.err = 0, ""
	s.mu.Unlock()
	s.publish(true)
	go func() {
		err := s.fetchAll()
		if err == nil {
			p := s.app.prefs()
			p.Search = true
			err = s.app.setPrefs(p)
		}
		s.mu.Lock()
		s.percent = -1
		if err != nil {
			s.err = "The download failed: " + err.Error()
			log.Printf("search: %v", err)
		}
		s.mu.Unlock()
		s.publish(true)
		s.poke()
	}()
	return nil
}

func (s *searcher) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *searcher) fetchAll() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-s.app.quit:
			cancel()
		case <-ctx.Done():
		}
	}()
	var total, done int64
	for _, d := range downloads {
		total += d.size
	}
	for _, d := range downloads {
		target := filepath.Join(s.model.Dir, d.name)
		have := target
		if d.name == runtimeZip {
			have = filepath.Join(s.model.Dir, vision.RuntimeFile)
		}
		if _, err := os.Stat(have); err != nil {
			if err = fetchFile(ctx, d, target, func(n int64) {
				s.mu.Lock()
				s.percent = int((done + n) * 100 / total)
				s.mu.Unlock()
				s.publish(false)
			}); err != nil {
				return err
			}
			if d.name == runtimeZip {
				err = unpackRuntime(target, s.model.Dir)
				_ = os.Remove(target)
				if err != nil {
					return err
				}
			}
		}
		done += d.size
	}
	return nil
}

// fetchFile downloads a file and keeps it only if its content is the expected.
func fetchFile(ctx context.Context, d download, target string, progress func(int64)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stalled := time.AfterFunc(time.Minute, cancel)
	defer stalled.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", d.name, res.Status)
	}
	if err = os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	part := target + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	defer os.Remove(part)
	sum := sha256.New()
	var n int64
	buf := make([]byte, 256<<10)
	for err == nil {
		var k int
		k, err = res.Body.Read(buf)
		if n += int64(k); n > d.size {
			err = errors.New("too long")
		}
		sum.Write(buf[:k])
		if _, werr := f.Write(buf[:k]); werr != nil {
			err = werr
		}
		stalled.Reset(time.Minute)
		progress(n)
	}
	if cerr := f.Close(); err == io.EOF {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("%s: %w", d.name, err)
	}
	if hex.EncodeToString(sum.Sum(nil)) != d.sum {
		return fmt.Errorf("%s is not the expected file", d.name)
	}
	return os.Rename(part, target)
}

// unpackRuntime takes the library and its licences out of the archive.
func unpackRuntime(archive, dir string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	want := map[string]string{"/lib/" + vision.RuntimeFile: vision.RuntimeFile, "/LICENSE": "onnxruntime-LICENSE.txt",
		"/ThirdPartyNotices.txt": "onnxruntime-ThirdPartyNotices.txt"}
	found := 0
	for _, f := range z.File {
		_, inside, _ := strings.Cut(f.Name, "/")
		name := want["/"+inside]
		if name == "" {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(r, 100<<20))
		_ = r.Close()
		if err != nil {
			return err
		}
		if err = store.WriteFile(filepath.Join(dir, name), b); err != nil {
			return err
		}
		found++
	}
	if found != len(want) {
		return errors.New("the ONNX Runtime archive is incomplete")
	}
	return nil
}

// remove turns the search off and deletes everything it stored.
func (s *searcher) remove() error {
	p := s.app.prefs()
	p.Search = false
	if err := s.app.setPrefs(p); err != nil {
		return err
	}
	s.model.Delete()
	for _, c := range s.app.cameras() {
		c.vectors.clear()
	}
	s.publish(true)
	return nil
}

// touch keeps the model in memory for a while.
func (s *searcher) touch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idle == nil {
		s.idle = time.AfterFunc(modelIdle, s.model.Unload)
	} else {
		s.idle.Reset(modelIdle)
	}
}

// index looks at the preview pictures of all clips, the newest first, until
// the program ends.
func (s *searcher) index() {
	for {
		if s.app.prefs().Search && s.installed() && s.check() == nil {
			var wg sync.WaitGroup
			for _, c := range s.app.cameras() {
				wg.Add(1)
				go func() {
					defer wg.Done()
					s.indexCamera(c)
				}()
			}
			wg.Wait()
			trimCache(s.app.cache.Path("thumbs"), maxThumbCache)
		}
		select {
		case <-s.app.quit:
			return
		case <-s.wake:
		case <-time.After(indexEvery):
		}
	}
}

func (s *searcher) indexCamera(c *Camera) {
	have := c.vectors.starts()
	clips := c.clips.onCard()
	worked, failures := false, 0
	for i := len(clips) - 1; i >= 0; i-- {
		x := clips[i]
		if have[x.Start] || c.vectors.gaveUp(x.Start) || time.Now().Unix() < x.Start+int64(x.Duration)+30 {
			continue
		}
		for s.app.streaming() { // a live view or a download has priority
			if !s.app.sleep(5 * time.Second) {
				return
			}
		}
		if !s.app.prefs().Search {
			return
		}
		err := s.indexClip(c, x.Start)
		if err != nil {
			away := errors.As(err, new(unreachable))
			if !away {
				c.vectors.fail(x.Start)
			}
			log.Printf("%s: indexing clip %d: %v", c.Did, x.Start, err)
			// Give the base station a rest, and give up for now if that does not help.
			if failures++; away || failures >= 5 || !s.app.sleep(5*time.Second) {
				return
			}
			continue
		}
		failures = 0
		worked = true
		s.publish(false)
	}
	if worked {
		s.publish(true)
	}
}

func (s *searcher) indexClip(c *Camera, start int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	path, err := c.clips.thumb(ctx, start)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // overwritten meanwhile
	}
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		return err
	}
	s.touch()
	v, err := s.model.Picture(img)
	if !s.app.prefs().Search { // removed meanwhile
		return nil
	}
	if err != nil {
		return err
	}
	return c.vectors.add(start, v)
}

type match struct {
	Clip
	Did   string  `json:"did"`
	Score float32 `json:"score"`
}

// find returns the clips whose pictures fit the text best, best first.
func (s *searcher) find(text, did string, kind kindSet) ([]match, error) {
	if text = strings.TrimSpace(text); text == "" || len(text) > 300 {
		return nil, errors.New("describe what to look for in a few words")
	}
	if !s.app.prefs().Search || !s.installed() {
		return nil, errors.New("the search is not set up")
	}
	if err := s.check(); err != nil {
		return nil, err
	}
	s.touch()
	want, err := s.model.Text(text)
	if err != nil {
		return nil, err
	}
	out := []match{}
	for _, c := range s.app.cameras() {
		if did != "" && did != c.Did {
			continue
		}
		score := c.vectors.scores(want)
		for _, x := range c.clips.list() {
			if v, ok := score[x.Start]; ok && (kind == 0 || x.Kinds&kind != 0) {
				out = append(out, match{x, c.Did, v})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out[:min(len(out), searchShows)], nil
}

// vectorStore keeps the picture vectors of one camera. The file is a sequence
// of records: start (int64), number of vectors (uint32), their float32 values.
type vectorStore struct {
	cam    *Camera
	mu     sync.Mutex
	loaded bool
	at     map[int64][]vision.Vector
	failed map[int64]int
}

func (v *vectorStore) path() string {
	return v.cam.app.cache.Path("search", v.cam.Did+".siglip224")
}

func appendRecord(b []byte, start int64, list []vision.Vector) []byte {
	b = binary.LittleEndian.AppendUint64(b, uint64(start))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(list)))
	for _, x := range list {
		for _, f := range x {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(f))
		}
	}
	return b
}

// load reads the file once. Callers hold mu.
func (v *vectorStore) load() {
	if v.loaded {
		return
	}
	v.loaded, v.at = true, map[int64][]vision.Vector{}
	f, err := os.Open(v.path())
	if err != nil {
		return
	}
	r := bufio.NewReaderSize(f, 1<<20)
	records, good := 0, int64(0)
	for {
		var head [12]byte
		if _, err = io.ReadFull(r, head[:]); err != nil {
			break
		}
		n := binary.LittleEndian.Uint32(head[8:])
		if n == 0 || n > 16 {
			err = errors.New("damaged")
			break
		}
		b := make([]byte, int(n)*vision.Size*4)
		if _, err = io.ReadFull(r, b); err != nil {
			break
		}
		list := make([]vision.Vector, n)
		for i := range list {
			list[i] = make(vision.Vector, vision.Size)
			for j := range list[i] {
				list[i][j] = math.Float32frombits(binary.LittleEndian.Uint32(b[(i*vision.Size+j)*4:]))
			}
		}
		v.at[int64(binary.LittleEndian.Uint64(head[:]))] = list
		records++
		good += int64(len(head) + len(b))
	}
	_ = f.Close()
	if err != io.EOF { // the program was cut off while writing
		_ = os.Truncate(v.path(), good)
	}
	// Forget clips that are long gone, now and then.
	exists := map[int64]bool{}
	for _, x := range v.cam.clips.list() {
		exists[x.Start] = true
	}
	gone := 0
	for start := range v.at {
		if !exists[start] {
			gone++
		}
	}
	if len(exists) == 0 || gone+records-len(v.at) < 1000 {
		return
	}
	var all []byte
	for start, list := range v.at {
		if exists[start] {
			all = appendRecord(all, start, list)
		} else {
			delete(v.at, start)
		}
	}
	_ = store.WriteFile(v.path(), all)
}

func (v *vectorStore) starts() map[int64]bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.load()
	out := make(map[int64]bool, len(v.at))
	for start := range v.at {
		out[start] = true
	}
	return out
}

func (v *vectorStore) add(start int64, list []vision.Vector) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.load()
	if err := os.MkdirAll(filepath.Dir(v.path()), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(v.path(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(appendRecord(nil, start, list))
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		v.at[start] = slices.Clone(list)
	}
	return err
}

// scores compares every picture with a description. The best of its parts
// counts, because what matters is often small.
func (v *vectorStore) scores(want vision.Vector) map[int64]float32 {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.load()
	out := make(map[int64]float32, len(v.at))
	for start, list := range v.at {
		best := float32(-1)
		for _, x := range list {
			best = max(best, x.Dot(want))
		}
		out[start] = best
	}
	return out
}

func (v *vectorStore) fail(start int64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.failed == nil {
		v.failed = map[int64]int{}
	}
	v.failed[start]++
}

func (v *vectorStore) gaveUp(start int64) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.failed[start] >= 3
}

func (v *vectorStore) clear() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.at, v.loaded = nil, false
	_ = os.Remove(v.path())
}
