package app

import (
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"xiaomi-cameras/internal/micloud"
)

// name returns the camera's name, which can change in Mi Home at any time.
func (c *Camera) name() string {
	c.app.mu.Lock()
	defer c.app.mu.Unlock()
	return c.Name
}

// folder is where a camera's files go. It stays the same when the camera is
// renamed, so that saved clips are found again. Two cameras never share one.
func (a *App) folder(c *Camera) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.folders[c.Did] == "" {
		taken := func(name string) bool {
			for _, o := range a.cams {
				if o.Did != c.Did && strings.EqualFold(a.folders[o.Did], name) {
					return true
				}
			}
			return false
		}
		base := safeName(c.Name)
		name := base
		for n := 2; taken(name); n++ {
			name = fmt.Sprintf("%s (%d)", base, n)
		}
		a.folders[c.Did] = name
		if err := a.dir.SaveJSON("folders.json", a.folders); err != nil {
			log.Print(err)
		}
	}
	return filepath.Join(a.pref.Library, a.folders[c.Did])
}

func hasHan(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) })
}

// translate replaces Chinese default names. Xiaomi's list of all devices has
// them for some models, while its list per home has the names Mi Home shows.
func (a *App) translate(list []*micloud.Device) {
	ask := map[string]bool{}
	for _, d := range list {
		if d.IsCamera() && hasHan(d.Name) {
			if _, known := a.shown[d.Did+d.Name]; !known {
				ask[d.Region] = true
			}
		}
	}
	for region := range ask {
		names, err := a.homeNames(region)
		if err != nil {
			log.Printf("names: %v", err)
			continue
		}
		for _, d := range list {
			if name := names[d.Did]; name != "" && d.Region == region {
				a.shown[d.Did+d.Name] = name
			}
		}
	}
	for _, d := range list {
		if name := a.shown[d.Did+d.Name]; name != "" && hasHan(d.Name) {
			d.Name = name
		}
	}
}

func (a *App) homeNames(region string) (map[string]string, error) {
	cloud, err := a.acc.get()
	if err != nil {
		return nil, err
	}
	user, _ := cloud.UserToken()
	res, err := a.homes(region)
	if err != nil {
		return nil, err
	}
	var in struct {
		Own []struct {
			ID string `json:"id"`
		} `json:"homelist"`
	}
	if err = json.Unmarshal(res, &in); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, h := range in.Own {
		id, _ := strconv.ParseInt(h.ID, 10, 64)
		res, err = a.acc.call(region, "/v2/home/home_device_list", map[string]any{
			"home_owner": user, "home_id": id, "limit": 200, "start_did": "",
			"get_split_device": true, "support_smart_home": true,
		})
		if err != nil {
			return nil, err
		}
		var v struct {
			List []struct{ Did, Name string } `json:"device_info"`
		}
		if err = json.Unmarshal(res, &v); err != nil {
			return nil, err
		}
		for _, d := range v.List {
			out[d.Did] = strings.TrimSpace(d.Name)
		}
	}
	return out, nil
}
