package micloud

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

const appSID = "xiaomiio"

// Regions are the Mi Home data centres an account may have devices in.
var Regions = []string{"de", "cn", "sg", "us", "ru", "i2", "tw"}

// New returns a client for the Mi Home service.
func New() *Cloud { return NewCloud(appSID) }

// AwaitingCaptcha and AwaitingVerify report which login step is pending, so
// callers never invoke a step out of order.
func (c *Cloud) AwaitingCaptcha() bool { return c.auth != nil && c.auth["ick"] != "" }
func (c *Cloud) AwaitingVerify() bool  { return c.auth != nil && c.auth["flag"] != "" }

func randString(n int) string {
	const chars = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = chars[int(b[i])%len(chars)]
	}
	return string(b)
}

func apiBase(region string) string {
	if region == "" || region == "cn" {
		return "https://api.io.mi.com/app"
	}
	return "https://" + region + ".api.io.mi.com/app"
}

// Call performs an encrypted Mi Home API request in a region.
func (c *Cloud) Call(region, path string, params any) (json.RawMessage, error) {
	b, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return c.Request(apiBase(region), path, string(b), nil)
}

type Device struct {
	Did      string `json:"did"`
	Name     string `json:"name"`
	Model    string `json:"model"`
	MAC      string `json:"mac"`
	IP       string `json:"localip"`
	Online   bool   `json:"isOnline"`
	ParentID string `json:"parent_id"`
	SpecType string `json:"spec_type"`
	Region   string `json:"region"`
	Extra    struct {
		Firmware string `json:"fw_version"`
	} `json:"extra"`
}

func (d *Device) IsCamera() bool {
	for _, s := range []string{".camera.", ".cateye.", ".feeder."} {
		if strings.Contains(d.Model, s) {
			return true
		}
	}
	return false
}

// Devices lists every device on the account, across all regions. It also names
// the regions that did not answer, whose devices are unknown.
func (c *Cloud) Devices() (list []*Device, failed []string, err error) {
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		errs []error
		ok   bool
	)
	for _, region := range Regions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := c.Call(region, "/home/device_list", map[string]any{
				"getVirtualModel": true, "getHuamiDevices": 1,
				"get_split_device": false, "support_smart_home": true,
			})
			var v struct {
				List []*Device `json:"list"`
			}
			if err == nil {
				err = json.Unmarshal(res, &v)
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", region, err))
				failed = append(failed, region)
				return
			}
			ok = true
			for _, d := range v.List {
				d.Region = region
				list = append(list, d)
			}
		}()
	}
	wg.Wait()
	if !ok {
		return nil, failed, errors.Join(errs...)
	}
	return list, failed, nil
}
