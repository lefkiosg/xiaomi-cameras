package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"xiaomi-cameras/internal/miss"
)

const (
	codecH264 = 4
	codecH265 = 5
	codecPCMA = 1027
	codecOpus = 1032

	viewerQueue = 900
	maxGOP      = viewerQueue - 100
)

// frame is one media packet, as handed to viewers and the recorder.
type frame struct {
	codec uint32
	key   bool
	ts    uint64 // milliseconds, per track
	data  []byte
}

type viewer struct {
	frames chan frame
	state  chan string // connection state for the user interface
	skip   bool        // frames were lost: wait for the next keyframe
}

// live fans one camera stream out to any number of viewers. The camera only
// streams while someone is watching or recording, to spare its battery.
type live struct {
	cam     *Camera
	running sync.Mutex // one stream at a time: the old one must stop before the next starts

	mu      sync.Mutex
	viewers map[*viewer]struct{}
	cancel  context.CancelFunc
	gop     []frame // since the last keyframe, so new viewers start at once
	seen    [64]uint64
	seenN   int
	last    time.Time // last video frame
	failed  chan error
	sess    *miss.Session
	quality int
	speaker chan struct{} // the camera is ready for talkback
}

func newLive(c *Camera) *live {
	return &live{cam: c, viewers: map[*viewer]struct{}{}, failed: make(chan error, 1), speaker: make(chan struct{}, 1)}
}

func (l *live) active() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.viewers) > 0
}

func (l *live) join() *viewer {
	v := &viewer{frames: make(chan frame, viewerQueue), state: make(chan string, 8)}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.viewers[v] = struct{}{}
	for _, f := range l.gop {
		v.frames <- f
	}
	v.skip = len(l.gop) == 0
	if !l.last.IsZero() {
		v.state <- "live"
	}
	if l.cancel == nil {
		ctx, cancel := context.WithCancel(context.Background())
		l.cancel = cancel
		go l.run(ctx)
	}
	return v
}

func (l *live) leave(v *viewer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.viewers[v]; !ok {
		return
	}
	delete(l.viewers, v)
	if len(l.viewers) == 0 && l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
}

func (l *live) say(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for v := range l.viewers {
		select {
		case v.state <- s:
		default:
		}
	}
}

// run keeps the stream going until the last viewer leaves.
func (l *live) run(ctx context.Context) {
	l.running.Lock()
	defer l.running.Unlock()
	for attempt := 0; ctx.Err() == nil && !l.cam.removed(); attempt++ {
		began := time.Now()
		if l.cam.liveLink.wake {
			l.say("asleep")
		} else {
			l.say("connecting")
		}
		err := l.stream(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil && l.cam.liveLink.wake && attempt > 1 {
			// Waking it again and again would only drain its battery.
			l.say("failed: " + err.Error())
			l.mu.Lock()
			if ctx.Err() == nil {
				l.cancel()
				l.cancel = nil
			}
			l.mu.Unlock()
			return
		}
		if err != nil {
			l.say("error: " + err.Error())
		}
		if time.Since(began) > time.Minute {
			attempt = 0
		}
		select {
		case <-ctx.Done():
		case <-time.After(min(time.Duration(attempt+1)*2*time.Second, 20*time.Second)):
		}
	}
}

func (l *live) command(cmd uint32, extra map[string]any) error {
	l.mu.Lock()
	s := l.sess
	l.mu.Unlock()
	if s == nil {
		return errors.New("the camera is not streaming")
	}
	return s.Send(cmd, l.body(extra))
}

func (l *live) body(extra map[string]any) string {
	m := map[string]any{"sub_did": l.cam.Did}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func (l *live) stream(ctx context.Context) error {
	link := l.cam.liveLink
	sess, release, err := link.acquire(ctx)
	if err != nil {
		return err
	}
	defer release()
	select { // a failure of an earlier session
	case <-l.failed:
	default:
	}
	l.mu.Lock()
	l.sess, l.last, l.seenN, l.gop = sess, time.Time{}, 0, nil
	quality := l.quality
	l.mu.Unlock()
	dead := false // the session is of no use any more
	defer func() {
		l.mu.Lock()
		l.sess, l.last, l.gop = nil, time.Time{}, nil
		l.mu.Unlock()
		// Always tell the camera to stop, also when giving up, so it can sleep.
		// A dead session is closed instead: sending would wait for an answer.
		if dead {
			link.drop(sess)
			return
		}
		if sess.Send(miss.CmdVideoStop, l.body(nil)) == nil {
			_ = sess.Send(miss.CmdAudioStop, l.body(nil))
		}
	}()
	l.say("waking")
	start := time.Now()
	begin := func() error {
		if err := sess.Send(miss.CmdVideoStart, l.body(map[string]any{"videoquality": quality})); err != nil {
			return err
		}
		return sess.Send(miss.CmdAudioStart, l.body(nil))
	}
	if err = begin(); err != nil {
		dead = true
		return err
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	asked := start
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-l.failed:
			if errors.Is(err, errBusy) {
				return err
			}
			return fmt.Errorf("connection lost: %w", err)
		case <-tick.C:
			l.mu.Lock()
			last := l.last
			l.mu.Unlock()
			silent := time.Since(start)
			if !last.IsZero() {
				silent = time.Since(last)
			}
			if silent > 24*time.Second {
				dead = true
				return errors.New("the base station answers, but the camera does not send video")
			}
			if silent > 8*time.Second && time.Since(asked) > 8*time.Second {
				asked = time.Now()
				if err = begin(); err != nil {
					dead = true
					return err
				}
			}
		}
	}
}

func (l *live) onClosed(s *miss.Session, err error) {
	l.mu.Lock()
	current := l.sess == s
	l.mu.Unlock()
	if !current {
		return
	}
	select {
	case l.failed <- err:
	default:
	}
}

func (l *live) onPacket(p *miss.Packet) {
	f := frame{codec: p.Codec, ts: p.Timestamp, data: p.Payload}
	video := p.Codec == codecH264 || p.Codec == codecH265
	if video {
		f.key = isKeyframe(p.Codec, p.Payload)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.viewers) == 0 {
		return
	}
	// The relay path delivers some packets twice.
	id := uint64(p.Codec)<<32 | uint64(p.Seq)
	for _, s := range l.seen[:min(l.seenN, len(l.seen))] {
		if s == id {
			return
		}
	}
	l.seen[l.seenN%len(l.seen)] = id
	l.seenN++
	if video {
		if l.last.IsZero() {
			for v := range l.viewers {
				select {
				case v.state <- "live":
				default:
				}
			}
		}
		l.last = time.Now()
	}
	if f.key {
		l.gop = nil
	}
	if (f.key || len(l.gop) > 0) && len(l.gop) < maxGOP {
		l.gop = append(l.gop, f)
	}
	for v := range l.viewers {
		if video && f.key {
			v.skip = false
		}
		if video && v.skip {
			continue
		}
		select {
		case v.frames <- f:
		default: // a stuck viewer must not hold up the others
			v.skip = v.skip || video
		}
	}
}

// isKeyframe reports whether an Annex B access unit starts a decodable picture.
func isKeyframe(codec uint32, b []byte) bool {
	for i := 0; i+4 < len(b) && i < 512; i++ {
		if b[i] != 0 || b[i+1] != 0 || b[i+2] != 1 {
			continue
		}
		if codec == codecH264 {
			if t := b[i+3] & 0x1f; t == 5 || t == 7 {
				return true
			}
		} else if t := b[i+3] >> 1 & 0x3f; t >= 16 && t <= 21 || t == 32 {
			return true
		}
	}
	return false
}

func (l *live) onReply(cmd uint32, _ []byte) {
	if cmd == miss.CmdSpeakerReady {
		select {
		case l.speaker <- struct{}{}:
		default:
		}
	}
}

func (l *live) setQuality(q int) error {
	l.mu.Lock()
	l.quality = q
	l.mu.Unlock()
	return l.command(miss.CmdStreamCtrlReq, map[string]any{"videoquality": q})
}

// talk opens the camera's speaker. The returned function sends 8 kHz A-law.
func (l *live) talk(ctx context.Context) (func([]byte) error, error) {
	select {
	case <-l.speaker:
	default:
	}
	if err := l.command(miss.CmdSpeakerStart, nil); err != nil {
		return nil, err
	}
	select {
	case <-l.speaker:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(6 * time.Second):
		_ = l.command(miss.CmdSpeakerStop, nil)
		return nil, errors.New("the camera did not open its speaker")
	}
	return func(b []byte) error {
		l.mu.Lock()
		s := l.sess
		l.mu.Unlock()
		if s == nil {
			return errors.New("the camera is not streaming")
		}
		return s.WriteAudio(codecPCMA, b)
	}, nil
}

func (l *live) endTalk() { _ = l.command(miss.CmdSpeakerStop, nil) }

// shutdown stops the stream and waits until the camera has been told.
func (l *live) shutdown() {
	l.mu.Lock()
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.mu.Unlock()
	l.running.Lock()
	l.running.Unlock() //nolint:staticcheck // only waiting
}
