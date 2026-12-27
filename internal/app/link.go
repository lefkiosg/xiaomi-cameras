package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"xiaomi-cameras/internal/micloud"
	"xiaomi-cameras/internal/miss"
)

const linkIdle = 20 * time.Second

// link owns the single P2P session to a base station or stand-alone camera.
// Live video and memory card requests share it, because these devices accept
// very few sessions. It connects on first use and closes when idle.
type link struct {
	app    *App
	did    string
	region string
	host   string      // LAN address, may be empty; guarded by app.mu
	wake   bool        // sleeping camera that must be woken before it can connect
	gone   atomic.Bool // no camera uses this any more: never connect again

	mu    sync.Mutex // held while connecting
	sess  *miss.Session
	users int
	idle  *time.Timer
	began time.Time
	busy  *miss.Session // the session that was refused right away

	lmu   sync.Mutex
	lives []*live
}

func (l *link) handle(v *live) {
	if v != nil {
		l.lmu.Lock()
		l.lives = append(l.lives, v)
		l.lmu.Unlock()
	}
}

// forget stops passing media to v.
func (l *link) forget(v *live) {
	l.lmu.Lock()
	defer l.lmu.Unlock()
	l.lives = slices.DeleteFunc(l.lives, func(x *live) bool { return x == v })
}

func (l *link) key() string { return fmt.Sprint(l.did, l.wake) }

func (l *link) each(f func(*live)) {
	l.lmu.Lock()
	defer l.lmu.Unlock()
	for _, v := range l.lives {
		f(v)
	}
}

// acquire returns the open session, connecting when needed.
func (l *link) acquire(ctx context.Context) (*miss.Session, func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if l.sess == nil {
		s, err := l.dial(ctx)
		if l.gone.Load() {
			if err == nil {
				_ = s.Close()
			}
			return nil, nil, errGone
		}
		if err != nil {
			if ctx.Err() == nil {
				l.app.lookAgain()
			}
			return nil, nil, err
		}
		l.sess, l.began = s, time.Now()
		go l.commands(s)
		go l.media(s)
	}
	if l.idle != nil {
		l.idle.Stop()
		l.idle = nil
	}
	l.users++
	return l.sess, sync.OnceFunc(l.release), nil
}

func (l *link) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.users--
	if l.users > 0 || l.sess == nil {
		return
	}
	s := l.sess
	if l.wake {
		// The camera falls asleep now, and the session with it, without a word.
		l.sess = nil
		go func() { _ = s.Close() }()
		return
	}
	l.idle = time.AfterFunc(linkIdle, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.users == 0 && l.sess == s {
			l.sess = nil
			_ = s.Close()
		}
	})
}

// drop closes a session that stopped answering.
func (l *link) drop(s *miss.Session) {
	l.mu.Lock()
	if l.sess == s {
		l.sess = nil
	}
	l.mu.Unlock()
	_ = s.Close()
}

func (l *link) commands(s *miss.Session) {
	for {
		cmd, data, err := s.Recv()
		if err != nil {
			return
		}
		l.each(func(v *live) { v.onReply(cmd, data) })
	}
}

func (l *link) media(s *miss.Session) {
	for {
		p, err := s.ReadPacket()
		if err != nil {
			log.Printf("%s: session ended: %v", l.did, err)
			if l.refused(s) {
				err = errBusy
				l.app.lookAgain()
			}
			l.drop(s)
			l.each(func(v *live) { v.onClosed(s, err) })
			return
		}
		l.each(func(v *live) { v.onPacket(p) })
	}
}

// refused reports whether the camera hung up right after the start, which it
// does when it already serves somebody else.
func (l *link) refused(s *miss.Session) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sess == s && !l.gone.Load() && time.Since(l.began) < 2*time.Second {
		l.busy = s
	}
	return l.busy == s
}

func (l *link) keys() (k *micloud.SessionKeys, err error) {
	err = l.app.acc.do(func(c *micloud.Cloud) (e error) {
		if l.wake {
			k, e = c.WakeKeys(l.region, l.did)
		} else {
			k, e = c.CameraKeys(l.region, l.did)
		}
		return e
	})
	if err == nil && k.Vendor != 4 {
		err = fmt.Errorf("this camera uses a video protocol (type %d) the app does not support", k.Vendor)
	}
	return
}

// dial tries the local network first, then Xiaomi's relay, and remembers what
// worked. Every attempt needs fresh keys.
func (l *link) dial(ctx context.Context) (*miss.Session, error) {
	routes := []string{"lan", "relay", "relay"}
	l.app.mu.Lock()
	host := l.host
	l.app.mu.Unlock()
	if host == "" || l.app.lastRoute(l.did) == "relay" {
		routes = routes[1:]
	}
	if l.wake {
		routes = routes[:1] // every try costs it battery
	}
	var last error
	for _, r := range routes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if l.gone.Load() {
			return nil, errGone
		}
		k, err := l.keys()
		if err != nil {
			return nil, err
		}
		start := time.Now()
		s, err := miss.Dial(miss.Keys{
			Host: host, Transport: r, P2PID: k.P2PID, Servers: k.Servers,
			ClientPublic: k.ClientPublic, ClientPrivate: k.ClientPrivate,
			DevicePublic: k.DevicePublic, Sign: k.Sign,
		})
		if err == nil {
			log.Printf("%s: connected by %s in %.1fs", l.did, r, time.Since(start).Seconds())
			l.app.setRoute(l.did, r)
			return s, nil
		}
		log.Printf("%s: %s: %v", l.did, r, err)
		last = err
	}
	if l.wake {
		return nil, errAwake
	}
	return nil, fmt.Errorf("could not reach the camera: %w", last)
}

var (
	errGone = errors.New("this camera was removed or paired anew")
	errBusy = errors.New("the base station is busy with another connection. Close the camera in Mi Home on your phone, or wait a minute or two")
)

var errAwake = errors.New("the camera woke up but did not come online for video. Its saved clips still work")

// close ends the session properly; base stations otherwise keep it open for a
// while and refuse new ones.
func (l *link) close() {
	l.mu.Lock()
	s := l.sess
	l.sess = nil
	l.mu.Unlock()
	if s != nil {
		_ = s.Close()
	}
}
