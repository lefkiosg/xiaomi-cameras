package app

import (
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"xiaomi-cameras/internal/micloud"
	"xiaomi-cameras/internal/store"
)

var errSignedOut = errors.New("not signed in")

// account owns the Xiaomi session and renews it when the service token expires.
type account struct {
	dir      store.Dir
	mu       sync.Mutex
	cloud    *micloud.Cloud // nil when signed out
	pending  *micloud.Cloud // login waiting for a captcha or code
	renewed  time.Time
	refusals int // of the saved session in a row
}

// restore signs in with the saved session, if any.
func (a *account) restore() error {
	s, err := a.dir.LoadSession()
	if err != nil {
		return errSignedOut
	}
	c := micloud.New()
	err = c.LoginWithToken(s.UserID, s.Token)
	a.mu.Lock()
	defer a.mu.Unlock()
	if errors.Is(err, micloud.ErrRefused) {
		a.refusals++
	}
	if err != nil {
		return err
	}
	a.cloud, a.renewed, a.refusals = c, time.Now(), 0
	if id, token := c.UserToken(); token != s.Token { // Xiaomi replaced it
		if err = a.dir.SaveSession(store.Session{UserID: id, Token: token}); err != nil {
			log.Print(err)
		}
	}
	return nil
}

// refused reports that the saved session is no longer valid, for example after
// a change of password. Once could be a mistake of the server.
func (a *account) refused() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.refusals >= 2
}

type loginInput struct{ Username, Password, Captcha, Code string }

// login runs one step of the sign in. A *micloud.LoginError asks for the next.
func (a *account) login(in loginInput) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	var err error
	switch {
	case in.Username != "" && in.Password != "":
		a.pending = micloud.New()
		err = a.pending.Login(in.Username, in.Password)
	case in.Captcha != "" && a.pending != nil && a.pending.AwaitingCaptcha():
		err = a.pending.LoginWithCaptcha(in.Captcha)
	case in.Code != "" && a.pending != nil && a.pending.AwaitingVerify():
		err = a.pending.LoginWithVerify(in.Code)
	default:
		return errors.New("enter your Xiaomi account and password to start again")
	}
	if err != nil {
		return err
	}
	id, token := a.pending.UserToken()
	if err = a.dir.SaveSession(store.Session{UserID: id, Token: token}); err != nil {
		return err
	}
	a.cloud, a.pending, a.renewed = a.pending, nil, time.Now()
	a.refusals = 0
	return nil
}

func (a *account) logout() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cloud, a.pending, a.refusals = nil, nil, 0
	return a.dir.ClearSession()
}

func (a *account) get() (*micloud.Cloud, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cloud == nil {
		return nil, errSignedOut
	}
	return a.cloud, nil
}

// do calls the cloud, renewing an expired session once.
func (a *account) do(f func(*micloud.Cloud) error) error {
	c, err := a.get()
	if err != nil {
		return err
	}
	err = f(c)
	if err == nil || !strings.Contains(err.Error(), "401") && !strings.Contains(err.Error(), "auth err") {
		return err
	}
	a.mu.Lock()
	recent := a.cloud == c && time.Since(a.renewed) < time.Minute
	a.mu.Unlock()
	if recent {
		return err
	}
	if rerr := a.restore(); rerr != nil {
		return errors.Join(err, rerr)
	}
	if c, err = a.get(); err != nil {
		return err
	}
	return f(c)
}

func (a *account) call(region, path string, params any) (res json.RawMessage, err error) {
	err = a.do(func(c *micloud.Cloud) (e error) {
		res, e = c.Call(region, path, params)
		return e
	})
	return
}
