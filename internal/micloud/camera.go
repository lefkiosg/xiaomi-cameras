package micloud

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AlexxIT/go2rtc/pkg/xiaomi/crypto"

	"xiaomi-cameras/internal/cs2"
)

// SessionKeys are one-time credentials for a P2P camera session.
type SessionKeys struct {
	Vendor        int
	ClientPublic  string
	ClientPrivate string
	DevicePublic  string
	Sign          string
	P2PID         string
	Servers       []string
}

// ErrAsleep is returned when a battery camera is not running its video core.
var ErrAsleep = errors.New("camera is asleep")

// CameraKeys asks the cloud for session keys.
func (c *Cloud) CameraKeys(region, did string) (*SessionKeys, error) {
	pub, priv, err := crypto.GenerateKey()
	if err != nil {
		return nil, err
	}
	res, err := c.Call(region, "/v2/device/miss_get_vendor", map[string]any{
		"app_pubkey": hex.EncodeToString(pub), "did": did, "support_vendors": "TUTK_CS2_MTP",
	})
	if err != nil {
		if strings.Contains(err.Error(), "rpc response") {
			return nil, fmt.Errorf("%w (%v)", ErrAsleep, err)
		}
		return nil, err
	}
	var v struct {
		Vendor struct {
			ID     int `json:"vendor"`
			Params struct {
				P2PID string `json:"p2p_id"`
				Init  string `json:"init_string"`
			} `json:"vendor_params"`
		} `json:"vendor"`
		PublicKey string `json:"public_key"`
		Sign      string `json:"sign"`
	}
	if err = json.Unmarshal(res, &v); err != nil {
		return nil, err
	}
	servers, _ := cs2.DecodeInitString(v.Vendor.Params.Init)
	return &SessionKeys{
		Vendor: v.Vendor.ID, ClientPublic: hex.EncodeToString(pub), ClientPrivate: hex.EncodeToString(priv),
		DevicePublic: v.PublicKey, Sign: v.Sign, P2PID: v.Vendor.Params.P2PID, Servers: servers,
	}, nil
}

// RPC sends a local-protocol command to a device through the cloud.
func (c *Cloud) RPC(region, did, method string, params any) (json.RawMessage, error) {
	return c.Call(region, "/home/rpc/"+did, map[string]any{"id": 1, "method": method, "params": params})
}

// WakeKeys returns session keys, waking the camera first if it sleeps.
func (c *Cloud) WakeKeys(region, did string) (*SessionKeys, error) {
	k, err := c.CameraKeys(region, did)
	if !errors.Is(err, ErrAsleep) {
		return k, err
	}
	if err = c.WakeHost(region, did); err != nil {
		return nil, err
	}
	for range 15 {
		time.Sleep(time.Second)
		if k, err = c.CameraKeys(region, did); err == nil {
			time.Sleep(3 * time.Second) // the video core accepts connections a little later
			return k, nil
		}
	}
	return nil, err
}

// WakeHost boots the video core the way the Mi Home app does.
func (c *Cloud) WakeHost(region, did string) error {
	_, err := c.RPC(region, did, "wakeup_host", map[string]any{})
	return err
}
