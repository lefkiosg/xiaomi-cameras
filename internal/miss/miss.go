// Package miss speaks Xiaomi's camera session protocol over CS2 P2P.
// It covers cameras behind a base station, two-way audio and recordings on the
// memory card.
package miss

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/AlexxIT/go2rtc/pkg/xiaomi/crypto"
	"xiaomi-cameras/internal/cs2"
)

const (
	CmdAuthReq       = 0x100
	CmdVideoStart    = 0x102
	CmdVideoStop     = 0x103
	CmdAudioStart    = 0x104
	CmdAudioStop     = 0x105
	CmdSpeakerStart  = 0x106
	CmdSpeakerReady  = 0x107
	CmdSpeakerStop   = 0x108
	CmdStreamCtrlReq = 0x109
	CmdEncoded       = 0x1001
	encodedBE        = 0x01100000
)

// Keys are the per-session credentials issued by the Mi Home cloud.
type Keys struct {
	Host          string
	Transport     string
	ClientPublic  string
	ClientPrivate string
	DevicePublic  string
	Sign          string
	P2PID         string
	Servers       []string
}

type Session struct {
	conn  *cs2.Conn
	key   []byte
	rdt   chan []byte
	rdtMu sync.Mutex
}

type Packet struct {
	Codec, Seq, Flags uint32
	Timestamp         uint64
	Header            []byte
	Payload           []byte
}

func Dial(k Keys) (*Session, error) {
	key, err := crypto.CalcSharedKey(k.DevicePublic, k.ClientPrivate)
	if err != nil {
		return nil, err
	}
	conn, err := connect(k)
	if err != nil {
		return nil, err
	}
	s := &Session{conn: conn, key: key, rdt: make(chan []byte, 256)}
	_ = conn.SetDeadline(time.Now().Add(25 * time.Second))
	auth, _ := json.Marshal(map[string]any{
		"public_key": k.ClientPublic, "sign": k.Sign, "uuid": "", "support_encrypt": 0,
	})
	if err = conn.WriteCommand(CmdAuthReq, auth); err == nil {
		var data []byte
		if _, data, err = conn.ReadCommand(); err == nil {
			var v struct {
				Result string `json:"result"`
			}
			_ = json.Unmarshal(trim(data), &v)
			if v.Result != "success" {
				err = fmt.Errorf("miss: auth refused: %.200q", data)
			}
		}
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	go s.rdtLoop()
	return s, nil
}

func connect(k Keys) (*cs2.Conn, error) {
	switch k.Transport {
	case "lan":
		return cs2.DialLAN(k.Host, "", k.P2PID)
	case "cloud":
		return cs2.DialServers(k.P2PID, k.Servers, "", false)
	case "race":
		return cs2.DialServers(k.P2PID, k.Servers, "", true)
	case "relay":
		return cs2.DialRelay(k.P2PID, k.Servers)
	}
	return cs2.Dial(k.Host, k.Transport)
}

func trim(b []byte) []byte {
	for len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	return b
}

func (s *Session) Protocol() string              { return s.conn.Protocol() }
func (s *Session) SetDeadline(t time.Time) error { return s.conn.SetDeadline(t) }
func (s *Session) Close() error                  { return s.conn.Close() }

// Send writes an encrypted command.
func (s *Session) Send(cmd uint32, body string) error {
	data := append(binary.BigEndian.AppendUint32(nil, cmd), body...)
	data, err := crypto.Encode(data, s.key)
	if err != nil {
		return err
	}
	return s.conn.WriteCommand(CmdEncoded, data)
}

// Recv reads the next command, decrypting it when needed.
func (s *Session) Recv() (uint32, []byte, error) {
	cmd, data, err := s.conn.ReadCommand()
	if err != nil {
		return 0, nil, err
	}
	if cmd == CmdEncoded || cmd == encodedBE { // base stations answer in network byte order
		if data, err = crypto.Decode(data, s.key); err != nil {
			return 0, nil, err
		}
		if len(data) >= 4 {
			return binary.BigEndian.Uint32(data), trim(data[4:]), nil
		}
	}
	return cmd, trim(data), nil
}

func (s *Session) ReadPacket() (*Packet, error) {
	hdr, payload, err := s.conn.ReadPacket()
	if err != nil {
		return nil, err
	}
	if payload, err = crypto.Decode(payload, s.key); err != nil {
		return nil, err
	}
	return &Packet{
		Codec:     binary.LittleEndian.Uint32(hdr[4:]),
		Seq:       binary.LittleEndian.Uint32(hdr[8:]),
		Flags:     binary.LittleEndian.Uint32(hdr[12:]),
		Timestamp: binary.LittleEndian.Uint64(hdr[16:]),
		Header:    hdr,
		Payload:   payload,
	}, nil
}

// WriteAudio sends one packet of talkback audio.
func (s *Session) WriteAudio(codec uint32, payload []byte) error {
	payload, err := crypto.Encode(payload, s.key)
	if err != nil {
		return err
	}
	hdr := make([]byte, 32)
	binary.LittleEndian.PutUint32(hdr, uint32(len(payload)))
	binary.LittleEndian.PutUint32(hdr[4:], codec)
	binary.LittleEndian.PutUint64(hdr[16:], uint64(time.Now().UnixMilli()))
	return s.conn.WritePacket(hdr, payload)
}
