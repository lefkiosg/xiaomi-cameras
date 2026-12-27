// Derived from go2rtc (MIT, (c) 2022 Alexey Khit) with the remote access changes
// of MiHomeHub (GPL-3.0, https://github.com/Feiyudevs/MiHomeHub).

package cs2

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"time"
)

// CS2 cloud relay (relay-media). Flow, as implemented by the Mi Home app and
// verified against a working third-party client:
//
//	0x20 (p2p_id + timestamp) + 0x67 x3 to every rendezvous server :32100
//	-> 0x01 (our STUN mapping), 0x40 (camera addresses), 0x82 (media endpoint + 4B token)
//	0x83 (token + block17 + zeros7) x4 and 0x70 (empty) to every 0x82 endpoint
//	-> 0x71 from the chosen media server
//	0x72 -> 0x73 {nonce4, port BE}
//	0x80 x5 (block17 + 0000 + 02 + portLE + ipREV + zeros8 + nonce4) to every server
//	0x83 (nonce + block17 + zeros7) x10 to the session port
//	-> 0x84 and/or 0x28 from the session server, echo 0x28 (flag 02 + our local sockaddr)
//	-> 0xF9 auth carrying the session endpoint, media follows
//
// Two details cost the most time: the 0x20 tail must be a big-endian timestamp
// (a sockaddr there makes the relay answer ff000000 and never join), and the
// 0x83 punch must echo the per-session token/nonce instead of a random value.

const (
	msgRlyListReq  = 0x67
	msgRlyTo       = 0x82
	msgRlyPkt      = 0x83
	msgRlyHello    = 0x70
	msgRlyHelloAck = 0x71
	msgRlyPort     = 0x72
	msgRlyPortAck  = 0x73
	msgRlyReq      = 0x80
	msgRlyReady    = 0x84
	msgMissSetup   = 0x28

	relayPort = 25000
)

func buildFrame(msgType byte, payload []byte) []byte {
	b := make([]byte, 4+len(payload))
	b[0] = magic
	b[1] = msgType
	binary.BigEndian.PutUint16(b[2:4], uint16(len(payload)))
	copy(b[4:], payload)
	return b
}

func buildAddrBlock(ip net.IP, port int) []byte {
	b := make([]byte, 16)
	v4 := ip.To4()
	if v4 == nil {
		return b
	}
	b[0], b[1] = 0x00, 0x02
	b[2] = byte(port)
	b[3] = byte(port >> 8)
	b[4], b[5], b[6], b[7] = v4[3], v4[2], v4[1], v4[0]
	return b
}

// ---- CS2-Network proprietary stream cipher (0xF9 auth only) ----

const cs2CryptoKey = "SSD@cs2-network."

var cs2LookupTable = [256]byte{
	0x7c, 0x9c, 0xe8, 0x4a, 0x13, 0xde, 0xdc, 0xb2, 0x2f, 0x21, 0x23, 0xe4, 0x30, 0x7b, 0x3d, 0x8c,
	0xbc, 0x0b, 0x27, 0x0c, 0x3c, 0xf7, 0x9a, 0xe7, 0x08, 0x71, 0x96, 0x00, 0x97, 0x85, 0xef, 0xc1,
	0x1f, 0xc4, 0xdb, 0xa1, 0xc2, 0xeb, 0xd9, 0x01, 0xfa, 0xba, 0x3b, 0x05, 0xb8, 0x15, 0x87, 0x83,
	0x28, 0x72, 0xd1, 0x8b, 0x5a, 0xd6, 0xda, 0x93, 0x58, 0xfe, 0xaa, 0xcc, 0x6e, 0x1b, 0xf0, 0xa3,
	0x88, 0xab, 0x43, 0xc0, 0x0d, 0xb5, 0x45, 0x38, 0x4f, 0x50, 0x22, 0x66, 0x20, 0x7f, 0x07, 0x5b,
	0x14, 0x98, 0x1d, 0x9b, 0xa7, 0x2a, 0xb9, 0xa8, 0xcb, 0xf1, 0xfc, 0x49, 0x47, 0x06, 0x3e, 0xb1,
	0x0e, 0x04, 0x3a, 0x94, 0x5e, 0xee, 0x54, 0x11, 0x34, 0xdd, 0x4d, 0xf9, 0xec, 0xc7, 0xc9, 0xe3,
	0x78, 0x1a, 0x6f, 0x70, 0x6b, 0xa4, 0xbd, 0xa9, 0x5d, 0xd5, 0xf8, 0xe5, 0xbb, 0x26, 0xaf, 0x42,
	0x37, 0xd8, 0xe1, 0x02, 0x0a, 0xae, 0x5f, 0x1c, 0xc5, 0x73, 0x09, 0x4e, 0x69, 0x24, 0x90, 0x6d,
	0x12, 0xb3, 0x19, 0xad, 0x74, 0x8a, 0x29, 0x40, 0xf5, 0x2d, 0xbe, 0xa5, 0x59, 0xe0, 0xf4, 0x79,
	0xd2, 0x4b, 0xce, 0x89, 0x82, 0x48, 0x84, 0x25, 0xc6, 0x91, 0x2b, 0xa2, 0xfb, 0x8f, 0xe9, 0xa6,
	0xb0, 0x9e, 0x3f, 0x65, 0xf6, 0x03, 0x31, 0x2e, 0xac, 0x0f, 0x95, 0x2c, 0x5c, 0xed, 0x39, 0xb7,
	0x33, 0x6c, 0x56, 0x7e, 0xb4, 0xa0, 0xfd, 0x7a, 0x81, 0x53, 0x51, 0x86, 0x8d, 0x9f, 0x77, 0xff,
	0x6a, 0x80, 0xdf, 0xe2, 0xbf, 0x10, 0xd7, 0x75, 0x64, 0x57, 0x76, 0xf3, 0x55, 0xcd, 0xd0, 0xc8,
	0x18, 0xe6, 0x36, 0x41, 0x62, 0xcf, 0x99, 0xf2, 0x32, 0x4c, 0x67, 0x60, 0x61, 0x92, 0xca, 0xd3,
	0xea, 0x63, 0x7d, 0x16, 0xb6, 0x8e, 0xd4, 0x68, 0x35, 0xc3, 0x52, 0x9d, 0x46, 0x44, 0x1e, 0x17,
}

func deriveCryptoKey(key []byte) [4]byte {
	var c [4]byte
	n := len(key)
	if n > 20 {
		n = 20
	}
	for i := 0; i < n; i++ {
		b := key[i]
		c[0] += b
		c[1] -= b
		c[2] += b / 3
		c[3] ^= b
	}
	return c
}

func selectTableElement(c [4]byte, prev byte) byte {
	return cs2LookupTable[byte(prev+c[prev&3])]
}

func encryptP2P(plain []byte) []byte {
	c := deriveCryptoKey([]byte(cs2CryptoKey))
	out := make([]byte, len(plain))
	var prev byte
	for i, p := range plain {
		out[i] = p ^ selectTableElement(c, prev)
		prev = out[i]
	}
	return out
}

// ---- packet builders ----

// buildCloudConnectTS is the relay-validated 0x20 form: block + zeros2 +
// big-endian unix timestamp. The old sockaddr tail is kept separately because
// the mainland clusters accepted it for direct punching.
func buildCloudConnectTS(block []byte) []byte {
	payload := make([]byte, 36)
	copy(payload[0:20], block)
	binary.BigEndian.PutUint32(payload[22:26], uint32(time.Now().Unix()))
	return buildFrame(0x20, payload)
}

func buildCloudConnectSock(block []byte, ip net.IP, port uint16) []byte {
	payload := make([]byte, 36)
	copy(payload[0:20], block)
	copy(payload[20:36], buildAddrBlock(ip, int(port)))
	return buildFrame(0x20, payload)
}

var cloudAuthFlags = [16]byte{
	0x00, 0x00, 0x00, 0x06, 0x00, 0x14, 0x00, 0x01,
	0x00, 0x88, 0x00, 0x00, 0x7a, 0x00, 0x00, 0x00,
}

// buildCloudAuth encrypts the 84-byte 0xF9 plaintext. device may be nil for the
// first auth; the relay-media handoff fills it with the session endpoint.
func buildCloudAuth(block []byte, localIP net.IP, localPort uint16, device *net.UDPAddr, wanIP net.IP, wanPort uint16, sessionID uint32, connectMs uint16) []byte {
	plain := make([]byte, 84)
	copy(plain[0:20], block)
	copy(plain[20:36], cloudAuthFlags[:])
	if sessionID != 0 {
		binary.BigEndian.PutUint32(plain[20:24], sessionID)
	}
	plain[23] = 0x01
	if connectMs != 0 {
		binary.BigEndian.PutUint16(plain[28:30], connectMs)
	} else {
		binary.BigEndian.PutUint16(plain[28:30], uint16(time.Now().UnixNano()))
	}
	if v4 := localIP.To4(); v4 != nil && localPort != 0 {
		plain[36], plain[37] = 0x00, 0x02
		binary.LittleEndian.PutUint16(plain[38:40], localPort)
		plain[40], plain[41], plain[42], plain[43] = v4[3], v4[2], v4[1], v4[0]
	}
	if wanIP == nil || wanPort == 0 {
		wanIP, wanPort = localIP, localPort
	}
	if v4 := wanIP.To4(); v4 != nil && wanPort != 0 {
		plain[52], plain[53] = 0x00, 0x02
		binary.LittleEndian.PutUint16(plain[54:56], wanPort)
		plain[56], plain[57], plain[58], plain[59] = v4[3], v4[2], v4[1], v4[0]
	}
	if device != nil {
		if v4 := device.IP.To4(); v4 != nil && device.Port != 0 {
			plain[68], plain[69] = 0x00, 0x02
			binary.LittleEndian.PutUint16(plain[70:72], uint16(device.Port))
			plain[72], plain[73], plain[74], plain[75] = v4[3], v4[2], v4[1], v4[0]
		}
	}
	return buildFrame(0xF9, encryptP2P(plain))
}

// relayReceiver reads from the shared socket while the relay handshake runs.
type relayReceiver struct {
	udp  *net.UDPConn
	buf  []byte
	last *net.UDPAddr
}

func (r *relayReceiver) recv(timeout time.Duration) ([]byte, *net.UDPAddr, error) {
	_ = r.udp.SetReadDeadline(time.Now().Add(timeout))
	for {
		n, src, err := r.udp.ReadFromUDP(r.buf)
		if err != nil {
			return nil, nil, err
		}
		if n < 4 || r.buf[0] != magic {
			continue
		}
		r.last = src
		return r.buf[:n], src, nil
	}
}

type handoffTok struct {
	addr  *net.UDPAddr
	token [4]byte
}

// dialRelay runs the relay-media handshake on an already bound UDP socket and
// returns a connection whose peer is the relay's session port.
func dialRelay(udp *net.UDPConn, localIP net.IP, localPort uint16, block []byte, servers []string) (net.Conn, error) {
	started := time.Now()
	rx := &relayReceiver{udp: udp, buf: make([]byte, 2048)}

	serverAddrs := make([]*net.UDPAddr, 0, len(servers))
	for _, s := range servers {
		if addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(s, strconv.Itoa(portP2PServer))); err == nil {
			serverAddrs = append(serverAddrs, addr)
		}
	}
	if len(serverAddrs) == 0 {
		return nil, errors.New("cs2: relay: no servers")
	}

	sessionID := uint32(time.Now().UnixNano() & 0xffff)
	req20 := buildCloudConnectTS(block)
	req20s := buildCloudConnectSock(block, localIP, localPort)
	reqF9 := buildCloudAuth(block, localIP, localPort, nil, nil, 0, sessionID, 0)
	req67 := buildFrame(msgRlyListReq, block)
	ping := []byte{magic, 0x00, 0x00, 0x00}
	punch := buildFrame(0x41, block)

	for _, sa := range serverAddrs {
		_, _ = udp.WriteToUDP(ping, sa)
		_, _ = udp.WriteToUDP(req20, sa)
		_, _ = udp.WriteToUDP(req20s, sa)
		_, _ = udp.WriteToUDP(reqF9, sa)
	}
	time.Sleep(250 * time.Millisecond)
	for i := 0; i < 3; i++ {
		for _, sa := range serverAddrs {
			_, _ = udp.WriteToUDP(req67, sa)
		}
		time.Sleep(30 * time.Millisecond)
	}

	var toks []handoffTok
	var seenTok = map[string]bool{}
	var wanIP net.IP
	var wanPort uint16
	var camAddr *net.UDPAddr

	collect := func(pkt []byte, src *net.UDPAddr) {
		switch pkt[1] {
		case 0x01:
			if len(pkt) >= 12 {
				wanPort = binary.LittleEndian.Uint16(pkt[6:8])
				wanIP = net.IPv4(pkt[11], pkt[10], pkt[9], pkt[8])
				debugCloudf("relay stun wan=%s:%d", wanIP, wanPort)
			}
		case msgRlyTo:
			if len(pkt) < 24 {
				return
			}
			body := pkt[4:]
			addr := parseSockaddr(body[:16])
			if addr == nil || !punchable(localIP, addr) {
				return
			}
			var tk [4]byte
			copy(tk[:], body[16:20])
			key := addr.String() + string(tk[:])
			if seenTok[key] {
				return
			}
			seenTok[key] = true
			toks = append(toks, handoffTok{addr: addr, token: tk})
			debugCloudf("relay candidate %s token=%x", addr, tk)
		case 0x40:
			if len(pkt) >= 12 {
				port := int(binary.LittleEndian.Uint16(pkt[6:8]))
				ip := net.IPv4(pkt[11], pkt[10], pkt[9], pkt[8])
				if !ip.IsPrivate() {
					camAddr = &net.UDPAddr{IP: ip, Port: port}
				}
				debugCloudf("relay 0x40 camera=%s:%d", ip, port)
			}
		case 0x21, 0x69, 0x81:
			debugCloudf("relay phase A type=0x%02x from %s", pkt[1], src)
		}
	}

	stageEnd := time.Now().Add(2 * time.Second)
	for time.Now().Before(stageEnd) {
		pkt, src, err := rx.recv(200 * time.Millisecond)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return nil, err
		}
		collect(pkt, src)
	}
	if len(toks) == 0 {
		return nil, errors.New("cs2: relay: no candidates (camera offline?)")
	}

	punchTokens := func() {
		list := toks
		if len(list) > 12 {
			list = list[len(list)-12:]
		}
		for _, tk := range list {
			body := make([]byte, 0, 28)
			body = append(body, tk.token[:]...)
			// Registration must carry the full 20-byte UID. The relay matches
			// the device on the check tail, so a 17-byte prefix never links.
			body = append(body, block...)
			body = append(body, 0, 0, 0, 0)
			p83 := buildFrame(msgRlyPkt, body)
			for i := 0; i < 4; i++ {
				_, _ = udp.WriteToUDP(p83, tk.addr)
			}
		}
	}
	punchTokens()
	for _, tk := range toks {
		_, _ = udp.WriteToUDP([]byte{magic, msgRlyHello, 0x00, 0x00}, tk.addr)
	}

	var chosen *net.UDPAddr
	var sessNonce [4]byte
	var sessPort uint16
	got73 := false

	helloEnd := time.Now().Add(700 * time.Millisecond)
	for time.Now().Before(helloEnd) && chosen == nil {
		pkt, src, err := rx.recv(120 * time.Millisecond)
		if err != nil {
			continue
		}
		collect(pkt, src)
		if pkt[1] == msgRlyHelloAck {
			chosen = src
			debugCloudf("relay hello ack from %s", src)
		}
	}
	if chosen == nil {
		chosen = toks[0].addr
		debugCloudf("relay hello silent, using %s", chosen)
	}

	_, _ = udp.WriteToUDP([]byte{magic, msgRlyPort, 0x00, 0x00}, chosen)
	portEnd := time.Now().Add(900 * time.Millisecond)
	for time.Now().Before(portEnd) && !got73 {
		pkt, src, err := rx.recv(120 * time.Millisecond)
		if err != nil {
			continue
		}
		collect(pkt, src)
		if len(pkt) >= 12 && pkt[1] == msgRlyPortAck && src.IP.Equal(chosen.IP) && src.Port == chosen.Port {
			copy(sessNonce[:], pkt[4:8])
			sessPort = binary.BigEndian.Uint16(pkt[8:10])
			got73 = true
			debugCloudf("relay session port=%d nonce=%x", sessPort, sessNonce)
		}
	}

	var sessAddr *net.UDPAddr
	var p83Sess []byte
	if got73 && sessPort != 0 {
		sessAddr = &net.UDPAddr{IP: chosen.IP, Port: int(sessPort)}
		ip4 := chosen.IP.To4()
		intro := make([]byte, 0, 40)
		intro = append(intro, block...)
		intro = append(intro, 0, 0x02)
		var pl [2]byte
		binary.LittleEndian.PutUint16(pl[:], sessPort)
		intro = append(intro, pl[:]...)
		if ip4 != nil {
			intro = append(intro, ip4[3], ip4[2], ip4[1], ip4[0])
		} else {
			intro = append(intro, 0, 0, 0, 0)
		}
		intro = append(intro, 0, 0, 0, 0, 0, 0, 0, 0)
		intro = append(intro, sessNonce[:]...)
		req80 := buildFrame(msgRlyReq, intro)
		for _, sa := range serverAddrs {
			for i := 0; i < 5; i++ {
				_, _ = udp.WriteToUDP(req80, sa)
			}
		}
		body := make([]byte, 0, 28)
		body = append(body, sessNonce[:]...)
		body = append(body, block...)
		body = append(body, 0, 0, 0, 0)
		p83Sess = buildFrame(msgRlyPkt, body)
		for i := 0; i < 10; i++ {
			_, _ = udp.WriteToUDP(p83Sess, sessAddr)
		}
	}

	var sessFrom *net.UDPAddr
	result := time.Now().Add(6 * time.Second)
	var lastPunch, lastSessPunch, lastIntro, last67, last41 time.Time
	var introFrame []byte
	if got73 && sessAddr != nil {
		ip4 := chosen.IP.To4()
		p := make([]byte, 0, 40)
		p = append(p, block...)
		p = append(p, 0, 0x02)
		var pl [2]byte
		binary.LittleEndian.PutUint16(pl[:], sessPort)
		p = append(p, pl[:]...)
		if ip4 != nil {
			p = append(p, ip4[3], ip4[2], ip4[1], ip4[0])
		} else {
			p = append(p, 0, 0, 0, 0)
		}
		p = append(p, 0, 0, 0, 0, 0, 0, 0, 0)
		p = append(p, sessNonce[:]...)
		introFrame = buildFrame(msgRlyReq, p)
	}

	for time.Now().Before(result) && sessFrom == nil {
		if sessAddr != nil && p83Sess != nil && time.Since(lastSessPunch) > 250*time.Millisecond {
			for i := 0; i < 4; i++ {
				_, _ = udp.WriteToUDP(p83Sess, sessAddr)
			}
			lastSessPunch = time.Now()
		}
		if time.Since(lastPunch) > 1500*time.Millisecond {
			punchTokens()
			lastPunch = time.Now()
		}
		if time.Since(last41) > 500*time.Millisecond {
			for _, sa := range serverAddrs {
				_, _ = udp.WriteToUDP(punch, sa)
			}
			last41 = time.Now()
		}
		if time.Since(last67) > 2500*time.Millisecond {
			for _, sa := range serverAddrs {
				_, _ = udp.WriteToUDP(req67, sa)
			}
			last67 = time.Now()
		}
		if introFrame != nil && time.Since(lastIntro) > 2000*time.Millisecond {
			for _, sa := range serverAddrs {
				for i := 0; i < 5; i++ {
					_, _ = udp.WriteToUDP(introFrame, sa)
				}
			}
			lastIntro = time.Now()
		}

		pkt, src, err := rx.recv(200 * time.Millisecond)
		if err != nil {
			continue
		}
		collect(pkt, src)
		switch pkt[1] {
		case msgRlyReady, msgMissSetup:
			// Only the allocated session endpoint proves the camera joined.
			// Rendezvous servers also answer 0x84 right after a session is
			// created; treating that as ready hands back an empty stream.
			if sessAddr == nil || !src.IP.Equal(sessAddr.IP) || src.Port != sessAddr.Port {
				debugCloudf("relay ignoring 0x%02x from %s (session %s)", pkt[1], src, sessAddr)
				continue
			}
			sessFrom = src
			debugCloudf("relay connected from %s (0x%02x)", src, pkt[1])
		case msgRlyHelloAck:
			if sessAddr != nil && p83Sess != nil {
				for i := 0; i < 8; i++ {
					_, _ = udp.WriteToUDP(p83Sess, sessAddr)
				}
			}
		}
	}
	if sessFrom == nil {
		return nil, errors.New("cs2: relay: no session (relay-media did not answer)")
	}

	dev := sessAddr
	if dev == nil {
		dev = sessFrom
	}
	finalF9 := buildCloudAuth(block, localIP, localPort, dev, wanIP, wanPort, sessionID, uint16(time.Since(started).Milliseconds()%60000))
	for _, sa := range serverAddrs {
		for i := 0; i < 3; i++ {
			_, _ = udp.WriteToUDP(finalF9, sa)
		}
	}
	if camAddr != nil {
		for i := 0; i < 3; i++ {
			_, _ = udp.WriteToUDP(finalF9, camAddr)
		}
		debugCloudf("relay auth sent to camera %s", camAddr)
	}
	// The session server is the other side that has to hear the auth: it is what
	// asks the camera to start sending its stream into the session, so without
	// this the session stays open and empty (the camera never answers 0x100).
	if sessFrom != nil {
		for i := 0; i < 3; i++ {
			_, _ = udp.WriteToUDP(finalF9, sessFrom)
		}
		debugCloudf("relay auth sent to session %s", sessFrom)
	}

	_ = udp.SetReadDeadline(time.Time{})
	rc := &relayConn{
		udp: udp, relay: sessFrom, localIP: localIP, localPort: localPort,
		media: make(chan []byte, 512), done: make(chan struct{}),
		servers: serverAddrs, punch: punch, req67: req67, f9: finalF9,
	}
	if sessAddr != nil && p83Sess != nil {
		rc.sessAddr = sessAddr
		rc.p83 = p83Sess
	}
	if introFrame != nil {
		rc.intro = introFrame
	}
	go rc.pump()
	return rc, nil
}

// DialRelay opens a relay-only session (p2p=relay). It follows the minimal
// handshake of the verified third-party client: LIST_REQ1 -> RLY_TO ->
// register/HELLO -> RLY_PORT -> RLY_REQ -> RLY_RDY. The punching extras
// (0x20/0x41) and the 0xF9 auth are deliberately not sent here: the relay
// reads them as a LAN probe and answers without ever linking the camera.
func DialRelay(p2pID string, servers []string) (*Conn, error) {
	conn, err := relaySimple(p2pID, servers)
	if err != nil {
		return nil, err
	}
	return newConn(conn), nil
}

type relayCandidate struct {
	addr  *net.UDPAddr
	token [4]byte
}

func relaySimple(p2pID string, servers []string) (net.Conn, error) {
	return relaySimpleStop(p2pID, servers, nil)
}

func relaySimpleStop(p2pID string, servers []string, stop <-chan struct{}) (net.Conn, error) {
	if len(servers) == 0 {
		return nil, errors.New("cs2: relay: no p2p servers")
	}
	if dialStopped(stop) {
		return nil, errDialCancelled
	}
	block, err := p2pIDBlock(p2pID)
	if err != nil {
		return nil, err
	}
	serverAddrs := make([]*net.UDPAddr, 0, len(servers))
	for _, s := range servers {
		if a, e := net.ResolveUDPAddr("udp4", net.JoinHostPort(s, strconv.Itoa(portP2PServer))); e == nil {
			serverAddrs = append(serverAddrs, a)
		}
	}
	if len(serverAddrs) == 0 {
		return nil, errors.New("cs2: relay: bad p2p servers")
	}

	localIP := pickLocalIP(serverAddrs[0].IP.String())
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: localIP})
	if err != nil {
		udp, err = net.ListenUDP("udp4", nil)
		if err != nil {
			return nil, err
		}
	}
	fail := func(e error) (net.Conn, error) {
		_ = udp.Close()
		return nil, e
	}
	_ = udp.SetReadBuffer(1024 * 1024)

	port := uint16(0)
	if la, ok := udp.LocalAddr().(*net.UDPAddr); ok {
		port = uint16(la.Port)
	}

	// 1) LIST_REQ1 carries the device UID; every rendezvous server that knows
	// this camera answers RLY_TO with a relay endpoint and a 4-byte token.
	req67 := buildFrame(msgRlyListReq, block)
	for i := 0; i < 4; i++ {
		for _, sa := range serverAddrs {
			_, _ = udp.WriteToUDP(req67, sa)
		}
	}

	cands := make([]*relayCandidate, 0, 8)
	seen := make(map[string]bool)
	buf := make([]byte, 4096)
	addCandidate := func(p []byte) {
		if len(cands) >= 64 || len(p) < 20 {
			return
		}
		cp := int(p[2]) | int(p[3])<<8
		ip := net.IPv4(p[7], p[6], p[5], p[4])
		addr := &net.UDPAddr{IP: ip, Port: cp}
		// Skip private candidates that are not on our own subnet: they are the
		// camera's home LAN address and can never be reached from here. They used
		// to eat a whole registration round and show up as "no hello ack".
		if cp == 0 || !punchable(localIP, addr) {
			return
		}
		c := &relayCandidate{addr: addr}
		copy(c.token[:], p[16:20])
		key := c.addr.String() + "/" + fmt.Sprintf("%x", c.token)
		if seen[key] {
			return
		}
		seen[key] = true
		cands = append(cands, c)
	}
	deadline := time.Now().Add(2500 * time.Millisecond)
	lastList := time.Time{}
	for time.Now().Before(deadline) {
		if dialStopped(stop) {
			return fail(errDialCancelled)
		}
		if time.Since(lastList) > 500*time.Millisecond {
			for _, sa := range serverAddrs {
				_, _ = udp.WriteToUDP(req67, sa)
			}
			lastList = time.Now()
		}
		_ = udp.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
		n, _, e := udp.ReadFromUDP(buf)
		if e != nil || n < 4+20 || buf[0] != magic || buf[1] != msgRlyTo {
			continue
		}
		addCandidate(buf[4:])
	}
	if len(cands) == 0 {
		return fail(errors.New("cs2: relay: no candidates"))
	}
	debugCloudf("relay simple: %d candidates", len(cands))
	for _, c := range cands {
		debugCloudf("relay simple: candidate %s token=%x", c.addr, c.token)
	}

	// 2) register the UID with every candidate token, then HELLO. Ask for fresh
	// candidates while waiting too: tokens expire and one HELLO every 2.5s is
	// easy to lose on a busy or mobile link. Both are resent every 500ms.
	var chosen *net.UDPAddr
	helloDeadline := time.Now().Add(10 * time.Second)
	lastHello := time.Time{}
	lastRefresh := time.Now()
	for time.Now().Before(helloDeadline) && chosen == nil {
		if dialStopped(stop) {
			return fail(errDialCancelled)
		}
		if time.Since(lastRefresh) > 1*time.Second {
			for _, sa := range serverAddrs {
				_, _ = udp.WriteToUDP(req67, sa)
			}
			lastRefresh = time.Now()
		}
		if time.Since(lastHello) > 500*time.Millisecond {
			helloed := make(map[string]bool)
			for _, c := range cands {
				body := make([]byte, 0, 28)
				body = append(body, c.token[:]...)
				body = append(body, block...)
				body = append(body, 0, 0, 0, 0)
				pkt := buildFrame(msgRlyPkt, body)
				for i := 0; i < 4; i++ {
					_, _ = udp.WriteToUDP(pkt, c.addr)
				}
				if helloed[c.addr.String()] {
					continue
				}
				helloed[c.addr.String()] = true
				_, _ = udp.WriteToUDP(buildFrame(msgRlyHello, nil), c.addr)
			}
			lastHello = time.Now()
		}

		_ = udp.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
		n, src, e := udp.ReadFromUDP(buf)
		if e != nil || n < 4 || buf[0] != magic {
			continue
		}
		switch buf[1] {
		case msgRlyHelloAck:
			chosen = src
			debugCloudf("relay simple: hello ack from %s", src)
		case msgRlyTo:
			addCandidate(buf[4:])
		}
	}

	// 3) ask the relay for a session port; the answer carries a fresh 4-byte
	// token and the port in big-endian. Some relay nodes answer 0x72 without
	// ever sending 0x71, or the hello ack is lost on the way: probe every
	// candidate instead of giving up on the missing ack.
	if chosen == nil {
		debugCloudf("relay simple: no hello ack, probing session port on %d candidates", len(cands))
	}
	var sessToken [4]byte
	var relayAddr *net.UDPAddr
	deadline = time.Now().Add(3500 * time.Millisecond)
	lastPortAsk := time.Time{}
	for time.Now().Before(deadline) && relayAddr == nil {
		if dialStopped(stop) {
			return fail(errDialCancelled)
		}
		if time.Since(lastPortAsk) > 400*time.Millisecond {
			if chosen != nil {
				for i := 0; i < 4; i++ {
					_, _ = udp.WriteToUDP(buildFrame(msgRlyPort, nil), chosen)
				}
			} else {
				for _, c := range cands {
					_, _ = udp.WriteToUDP(buildFrame(msgRlyPort, nil), c.addr)
				}
			}
			lastPortAsk = time.Now()
		}
		_ = udp.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
		n, src, e := udp.ReadFromUDP(buf)
		if e != nil || n < 4+6 || buf[0] != magic || buf[1] != msgRlyPortAck {
			continue
		}
		if chosen != nil && !src.IP.Equal(chosen.IP) {
			continue
		}
		p := buf[4:]
		copy(sessToken[:], p[0:4])
		sessPort := int(p[4])<<8 | int(p[5])
		if sessPort == 0 {
			continue
		}
		relayAddr = &net.UDPAddr{IP: src.IP, Port: sessPort}
		debugCloudf("relay simple: session port=%d token=%x", sessPort, sessToken)
	}
	if relayAddr == nil {
		if chosen == nil {
			return fail(errors.New("cs2: relay: no hello ack"))
		}
		return fail(errors.New("cs2: relay: no session port"))
	}

	// 4) tell the rendezvous servers to pull the camera into this session, and
	// keep the NAT mapping on the new session port alive.
	req80 := make([]byte, 0, 40)
	req80 = append(req80, block...)
	req80 = append(req80, buildAddrBlock(relayAddr.IP, relayAddr.Port)...)
	req80 = append(req80, sessToken[:]...)
	req80Frame := buildFrame(msgRlyReq, req80)

	keepBody := make([]byte, 0, 28)
	keepBody = append(keepBody, sessToken[:]...)
	keepBody = append(keepBody, block...)
	keepBody = append(keepBody, 0, 0, 0, 0)
	keepAlive := buildFrame(msgRlyPkt, keepBody)

	ready := false
	joinDeadline := time.Now().Add(15 * time.Second)
	for attempt := 0; attempt < 8 && !ready && time.Now().Before(joinDeadline); attempt++ {
		if dialStopped(stop) {
			return fail(errDialCancelled)
		}
		for _, sa := range serverAddrs {
			_, _ = udp.WriteToUDP(req80Frame, sa)
		}
		for i := 0; i < 24; i++ {
			_, _ = udp.WriteToUDP(keepAlive, relayAddr)
		}
		slice := time.Now().Add(2 * time.Second)
		for time.Now().Before(slice) && !ready {
			if dialStopped(stop) {
				return fail(errDialCancelled)
			}
			_ = udp.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			n, src, e := udp.ReadFromUDP(buf)
			if e != nil || n < 4 || buf[0] != magic {
				continue
			}
			// The 0x84 may come back from a different port on the relay host
			// (the session server and the discovery port are not always the
			// same). Match the host only, like the verified client does —
			// requiring the exact port drops valid "camera joined" answers.
			if !src.IP.Equal(relayAddr.IP) {
				continue
			}
			// Only RLY_RDY means the session is linked. A 0x28 can arrive first
			// (or be retransmitted) and is answered by pump once the session is
			// live; treating it as "joined" starts the CS2 login too early.
			if buf[1] == msgRlyReady {
				ready = true
				debugCloudf("relay simple: ready from %s", src)
			}
		}
	}
	if !ready {
		return fail(errors.New("cs2: relay: camera did not join"))
	}
	if dialStopped(stop) {
		return fail(errDialCancelled)
	}

	_ = udp.SetReadDeadline(time.Time{})
	rc := &relayConn{
		udp: udp, relay: relayAddr, localIP: localIP, localPort: port,
		media: make(chan []byte, 512), done: make(chan struct{}),
	}
	rc.sessAddr = relayAddr
	go rc.pump()
	return rc, nil
}

// relayHandshake is the relay leg of the cloud race. It uses the same minimal
// handshake as DialRelay (the path verified against a real camera), and takes
// a stop channel so a winning punch can tear it down immediately.
func relayHandshake(p2pID string, servers []string, stop <-chan struct{}) (net.Conn, error) {
	return relaySimpleStop(p2pID, servers, stop)
}

// relayConn exposes the relay session as a net.Conn for the normal cs2 worker.
type relayConn struct {
	udp       *net.UDPConn
	relay     *net.UDPAddr
	localIP   net.IP
	localPort uint16

	servers   []*net.UDPAddr
	sessAddr  *net.UDPAddr
	p83       []byte
	intro     []byte
	punch     []byte
	req67     []byte
	f9        []byte
	media     chan []byte
	done      chan struct{}
	once      sync.Once
	connected bool
}

func (c *relayConn) push(pkt []byte) {
	cp := make([]byte, len(pkt))
	copy(cp, pkt)
	select {
	case c.media <- cp:
	default:
	}
}

// pump owns the socket: it answers relay control frames, keeps the session and
// the camera's introduction alive, and forwards media frames to Read.
func (c *relayConn) pump() {
	buf := make([]byte, 4096)
	var lastIntro, lastPunch, last67 time.Time
	var mediaSeen, ackSeen int
	for {
		select {
		case <-c.done:
			return
		default:
		}
		_ = c.udp.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		var n int
		var src *net.UDPAddr
		var err error
		if c.connected {
			n, err = c.udp.Read(buf)
			src = c.relay
		} else {
			n, src, err = c.udp.ReadFromUDP(buf)
		}
		if err == nil && n >= 4 && buf[0] == magic {
			switch buf[1] {
			case msgMissSetup:
				c.replySetup(buf[:n], src)
			case msgPing:
				if c.connected {
					_, _ = c.udp.Write([]byte{magic, msgPong, 0, 0})
				} else {
					_, _ = c.udp.WriteToUDP([]byte{magic, msgPong, 0, 0}, src)
				}
			case msgRlyPkt, msgRlyReq, msgRlyTo, msgRlyReady, msgRlyHelloAck, msgRlyPortAck,
				msgRlyListReq, 0x81, 0x69, 0x01, 0x21, 0x40:
				// control frames are consumed here, never handed to the worker
			case msgDrwAck:
				// This is the camera's ACK for a CH0 command (0x100 login and
				// friends). The cs2 worker is the only one that tracks
				// cmdAck; swallowing it here makes every WriteCommand time out
				// with "can't send command" even though the camera answered.
				if ackSeen < 3 {
					debugCloudf("relay ack src=%s", src)
					ackSeen++
				}
				c.push(buf[:n])
			default:
				// Media may arrive through the relay or directly from the camera
				// when both ends sit on the same LAN; log the first few sources so
				// a local test can tell the two apart.
				if buf[1] == msgDrw && mediaSeen < 3 {
					debugCloudf("relay media src=%s n=%d", src, n)
					mediaSeen++
				}
				c.push(buf[:n])
			}
		}

		now := time.Now()
		if len(c.intro) > 0 && now.Sub(lastIntro) > 2*time.Second {
			for _, sa := range c.servers {
				for i := 0; i < 5; i++ {
					_, _ = c.udp.WriteToUDP(c.intro, sa)
				}
			}
			lastIntro = now
		}
		if len(c.punch) > 0 && now.Sub(lastPunch) > 500*time.Millisecond {
			for _, sa := range c.servers {
				_, _ = c.udp.WriteToUDP(c.punch, sa)
			}
			lastPunch = now
		}
		if len(c.req67) > 0 && now.Sub(last67) > 2500*time.Millisecond {
			for _, sa := range c.servers {
				_, _ = c.udp.WriteToUDP(c.req67, sa)
			}
			last67 = now
		}
	}
}

func (c *relayConn) Read(b []byte) (int, error) {
	for {
		select {
		case pkt := <-c.media:
			return copy(b, pkt), nil
		case <-c.done:
			return 0, io.EOF
		}
	}
}

func (c *relayConn) Write(b []byte) (int, error) {
	if c.connected {
		n, err := c.udp.Write(b)
		if err != nil {
			debugCloudf("relay write error: %v", err)
		}
		return n, err
	}
	return c.udp.WriteToUDP(b, c.relay)
}

func (c *relayConn) Close() error {
	c.once.Do(func() { close(c.done) })
	return c.udp.Close()
}
func (c *relayConn) LocalAddr() net.Addr                { return c.udp.LocalAddr() }
func (c *relayConn) RemoteAddr() net.Addr               { return c.relay }
func (c *relayConn) SetDeadline(t time.Time) error      { return c.udp.SetDeadline(t) }
func (c *relayConn) SetReadDeadline(t time.Time) error  { return c.udp.SetReadDeadline(t) }
func (c *relayConn) SetWriteDeadline(t time.Time) error { return c.udp.SetWriteDeadline(t) }

// replySetup answers the Xiaomi 0x28 linking request. The payload is 88 bytes
// after the 4-byte relay header: flag 0xA1/0x01, session id at 4, external
// address at 40, marker at 56, local address at 64, compact address at 80.
func (c *relayConn) replySetup(pkt []byte, dst *net.UDPAddr) {
	if len(pkt) < 4+88 {
		return
	}
	req := pkt[4:]
	if req[0] != 0xA1 || req[1] != 0x01 {
		return
	}
	out := make([]byte, len(pkt))
	copy(out, pkt)
	debugCloudf("relay simple: setup req n=%d from %s to %s", len(pkt), dst, c.relay)
	out[5] = 0x02
	mode := os.Getenv("GO2RTC_RELAY_SETUP")
	write := func(b []byte) {
		var err error
		if c.connected {
			_, err = c.udp.Write(b)
		} else {
			_, err = c.udp.WriteToUDP(b, dst)
		}
		if err != nil {
			debugCloudf("relay setup write error: %v", err)
		}
	}
	if mode == "flag" {
		write(out)
		return
	}
	switch mode {
	case "tail":
		putAddrBlock(out[4:], 64, c.localIP, c.localPort)
		write(out)
		return
	case "head":
		putAddrBlock(out[4:], 40, c.localIP, c.localPort)
		write(out)
		return
	case "both":
		putAddrBlock(out[4:], 40, c.localIP, c.localPort)
		putCompactAddr(out[4:], 56, c.localIP, c.localPort)
		putAddrBlock(out[4:], 64, c.localIP, c.localPort)
		write(out)
		return
	case "compact":
		putCompactAddr(out[4:], 56, c.localIP, c.localPort)
		write(out)
		return
	}
	copy(out[4+56:4+60], []byte{0xFE, 0xFF, 0xFF, 0xFF})
	for i := 0; i < 4; i++ {
		out[4+60+i] = req[4+3-i]
	}
	if mode == "sid" {
		write(out)
		return
	}
	out[4+64], out[4+65] = 0x00, 0x02
	binary.LittleEndian.PutUint16(out[4+66:4+68], c.localPort)
	if v4 := c.localIP.To4(); v4 != nil {
		out[4+68], out[4+69], out[4+70], out[4+71] = v4[3], v4[2], v4[1], v4[0]
	}
	for i := 4 + 72; i < 4+80; i++ {
		out[i] = 0
	}
	if mode == "local" {
		write(out)
		return
	}
	// Compact form of the external address the relay reported at payload 40.
	out[4+80], out[4+81] = 0x02, 0x00
	out[4+82] = req[40+3]
	out[4+83] = req[40+2]
	copy(out[4+84:4+88], []byte{req[40+7], req[40+6], req[40+5], req[40+4]})
	debugCloudf("relay simple: setup reply=%x", out[4:])
	for i := 0; i < 3; i++ {
		write(out)
	}
}

// putAddrBlock writes a PPPP 16-byte address block: AF_INET, port LE, IP reversed.
func putAddrBlock(b []byte, off int, ip net.IP, port uint16) {
	b[off], b[off+1] = 0x00, 0x02
	binary.LittleEndian.PutUint16(b[off+2:off+4], port)
	v4 := ip.To4()
	if v4 == nil {
		v4 = net.IPv4zero.To4()
	}
	b[off+4], b[off+5], b[off+6], b[off+7] = v4[3], v4[2], v4[1], v4[0]
	for i := off + 8; i < off+16; i++ {
		b[i] = 0
	}
}

// putCompactAddr writes the 8-byte compact IPv4 form: 02 00 port BE, IP normal.
func putCompactAddr(b []byte, off int, ip net.IP, port uint16) {
	b[off], b[off+1] = 0x02, 0x00
	b[off+2] = byte(port >> 8)
	b[off+3] = byte(port)
	v4 := ip.To4()
	if v4 == nil {
		v4 = net.IPv4zero.To4()
	}
	copy(b[off+4:off+8], v4)
}
