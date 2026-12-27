package miss

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/AlexxIT/go2rtc/pkg/xiaomi/crypto"
)

// RDT is the session's reliable data channel. It serves the memory card in the
// camera or base station: file index, thumbnails and whole recordings.
//
// Requests are little endian uint32 words {command, 0, time, 0, channel}.
// Answers are {command, size, status} followed by size bytes, split over
// several messages. The layout follows the Mi Home plugin.
const (
	rdtVideo    = 1
	rdtThumb    = 5
	rdtFiles    = 6
	rdtChannels = 12

	maxRDTAnswer = 256 << 20
)

// Clip is a recording on the memory card.
type Clip struct {
	Start    int64 `json:"start"`    // unix seconds
	Duration int   `json:"duration"` // seconds
	Motion   bool  `json:"motion"`
	Saved    bool  `json:"saved"`
}

var (
	ErrNoData = errors.New("miss: no answer from the memory card")
	ErrClosed = errors.New("miss: session closed")
)

func (s *Session) rdtLoop() {
	defer close(s.rdt)
	for {
		msg, err := s.conn.ReadRDT()
		if err != nil {
			return
		}
		if msg, err = crypto.Decode(msg, s.key); err != nil {
			continue
		}
		select {
		case s.rdt <- msg:
		case <-time.After(5 * time.Second): // nobody is waiting for it
		}
	}
}

// request sends an RDT command and passes every complete answer to page until
// it returns true. idle is the longest accepted silence.
func (s *Session) request(req []byte, idle time.Duration, progress func(done, total int), page func(status uint32, b []byte) bool) error {
	s.rdtMu.Lock()
	defer s.rdtMu.Unlock()
	for len(s.rdt) > 0 {
		<-s.rdt
	}
	cmd := binary.LittleEndian.Uint32(req)
	enc, err := crypto.Encode(req, s.key)
	if err != nil {
		return err
	}
	if err = s.conn.WriteRDT(enc); err != nil {
		return err
	}
	var (
		data   []byte
		status uint32
		size   = -1
		timer  = time.NewTimer(idle)
	)
	defer timer.Stop()
	for {
		select {
		case msg, ok := <-s.rdt:
			if !ok {
				return ErrClosed
			}
			timer.Reset(idle)
			if size < 0 {
				if len(msg) < 12 || binary.LittleEndian.Uint32(msg) != cmd {
					continue
				}
				n := binary.LittleEndian.Uint32(msg[4:])
				if n > maxRDTAnswer {
					return fmt.Errorf("miss: implausible answer size %d", n)
				}
				size, status = int(n), binary.LittleEndian.Uint32(msg[8:])
				data, msg = make([]byte, 0, size), msg[12:]
			}
			data = append(data, msg...)
			if progress != nil {
				progress(min(len(data), size), size)
			}
			if len(data) >= size {
				if page(status, data[:size]) {
					return nil
				}
				size = -1
			}
		case <-timer.C:
			return ErrNoData
		}
	}
}

func rdtRequest(cmd uint32, start int64, channel int) []byte {
	b := make([]byte, 20)
	binary.LittleEndian.PutUint32(b, cmd)
	binary.LittleEndian.PutUint32(b[8:], uint32(start))
	binary.LittleEndian.PutUint32(b[16:], uint32(channel))
	return b
}

// Channels maps the DIDs of cameras behind a base station to channel numbers.
func (s *Session) Channels() (map[string]int, error) {
	var out map[string]int
	var perr error
	err := s.request([]byte{rdtChannels, 0, 0, 0}, 8*time.Second, nil, func(_ uint32, b []byte) bool {
		out, perr = parseChannels(b)
		return true
	})
	return out, errors.Join(err, perr)
}

func parseChannels(b []byte) (map[string]int, error) {
	var v struct {
		Sub []struct {
			Did     json.RawMessage `json:"subdid"`
			Channel int             `json:"channel"`
		} `json:"subdev_info"`
	}
	if err := json.Unmarshal(trim(b), &v); err != nil {
		return nil, fmt.Errorf("miss: channel map: %w", err)
	}
	out := map[string]int{}
	for _, d := range v.Sub {
		did := string(d.Did)
		if len(did) > 1 && did[0] == '"' {
			did = did[1 : len(did)-1]
		}
		out[did] = d.Channel
	}
	return out, nil
}

// Clips lists the recordings of a channel, oldest first.
func (s *Session) Clips(channel int) ([]Clip, error) {
	var out []Clip
	err := s.request(rdtRequest(rdtFiles, 0, channel), 12*time.Second, nil, func(_ uint32, b []byte) bool {
		out = parseClips(b)
		return true
	})
	return out, err
}

func parseClips(b []byte) []Clip {
	out := []Clip{}
	for ; len(b) >= 8; b = b[8:] {
		c := Clip{
			Start: int64(binary.LittleEndian.Uint32(b)), Duration: int(b[4]),
			Motion: b[5] == 1, Saved: b[6] != 0,
		}
		if c.Start == 0 || b[7] != 0 { // b[7]: being deleted
			continue
		}
		if c.Duration == 0 {
			c.Duration = 60
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// Thumb returns the JPEG preview of a recording.
func (s *Session) Thumb(channel int, start int64) ([]byte, error) {
	return s.file(rdtThumb, channel, start, nil)
}

// Video downloads a whole recording as MP4.
func (s *Session) Video(channel int, start int64, progress func(done, total int)) ([]byte, error) {
	return s.file(rdtVideo, channel, start, progress)
}

func (s *Session) file(cmd uint32, channel int, start int64, progress func(done, total int)) ([]byte, error) {
	var out []byte
	err := s.request(rdtRequest(cmd, start, channel), 15*time.Second, progress, func(_ uint32, b []byte) bool {
		out = b
		return true
	})
	if err == nil && len(out) == 0 {
		err = ErrNoData
	}
	return out, err
}
