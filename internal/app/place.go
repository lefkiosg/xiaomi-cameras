package app

import (
	"encoding/json"
	"log"
)

// place is where a camera is, as sorted by the user in Mi Home. Many people
// name a home after its address; Xiaomi stores no better location for cameras.
type place struct {
	HomeID string `json:"homeId,omitempty"`
	Home   string `json:"home,omitempty"`
	Room   string `json:"room,omitempty"`
}

// parsePlaces maps device numbers to the home and room they are in.
func parsePlaces(b []byte) (map[string]place, error) {
	type home struct {
		ID    string   `json:"id"`
		Name  string   `json:"name"`
		Dids  []string `json:"dids"`
		Rooms []struct {
			Name string   `json:"name"`
			Dids []string `json:"dids"`
		} `json:"roomlist"`
	}
	var in struct {
		Own    []home `json:"homelist"`
		Shared []home `json:"share_home_list"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, err
	}
	out := map[string]place{}
	for _, h := range append(in.Own, in.Shared...) {
		for _, did := range h.Dids {
			out[did] = place{h.ID, h.Name, ""}
		}
		for _, r := range h.Rooms {
			for _, did := range r.Dids {
				out[did] = place{h.ID, h.Name, r.Name}
			}
		}
	}
	return out, nil
}

func (a *App) homes(region string) (json.RawMessage, error) {
	return a.acc.call(region, "/v2/homeroom/gethome_merged", map[string]any{
		"fg": true, "fetch_share": true, "fetch_share_dev": true, "limit": 300, "app_ver": 7,
	})
}

// refreshPlaces looks up the home and room of every camera. A camera that is
// in no room of its own takes the place of its base station.
func (a *App) refreshPlaces() {
	regions := map[string]map[string]place{}
	for _, c := range a.cameras() {
		places, asked := regions[c.region]
		if !asked {
			res, err := a.homes(c.region)
			if err == nil {
				places, err = parsePlaces(res)
			}
			if err != nil {
				log.Printf("homes and rooms: %v", err)
			}
			regions[c.region] = places
		}
		if places == nil {
			continue // keep what is known
		}
		p, ok := places[c.Did]
		if !ok {
			p = places[c.BaseDid]
		}
		a.mu.Lock()
		c.place = p
		a.mu.Unlock()
	}
}
