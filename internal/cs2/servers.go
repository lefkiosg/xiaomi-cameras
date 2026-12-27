// Derived from go2rtc (MIT, (c) 2022 Alexey Khit) with the remote access changes
// of MiHomeHub (GPL-3.0, https://github.com/Feiyudevs/MiHomeHub).

package cs2

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

var debugCloud = os.Getenv("GO2RTC_CS2_DEBUG") != ""

// errDialCancelled is only used by the relay/punch race: the losing handshake
// is closed as soon as the other path succeeds.
var errDialCancelled = errors.New("cs2: dial cancelled")

func dialStopped(stop <-chan struct{}) bool {
	if stop == nil {
		return false
	}
	select {
	case <-stop:
		return true
	default:
		return false
	}
}

func debugCloudf(format string, args ...any) {
	if debugCloud {
		fmt.Printf("cs2: cloud: "+format+"\n", args...)
	}
}

// Cloud (P2P servers) handshake: the camera stays registered on the CS2
// rendezvous servers even when it is not on our LAN. We ask the servers where
// the camera's LAN/WAN addresses are (0x20 -> 0x21 + 0x40), then punch both
// (0x41) and keep the first camera that answers 0x42. From that point the
// existing Conn/worker code runs unchanged, so media still goes straight
// between the camera and us - no relay, no extra decode step.
//
// Servers come from miss_get_vendor's vendor_params.init_string, never
// hard-coded: they are region-specific and a foreign server answers
// RESULT_INVALID_PREFIX (0xFD) for a device it does not know.

const (
	msgP2PReq     = 0x20 // client -> server: where is this device?
	msgP2PReqAck  = 0x21 // server -> client: status
	msgPunchTo    = 0x40 // server -> client: device sockaddr (LAN and/or WAN)
	portP2PServer = 32100
)

// FallbackServers is the same short list the phone app falls back to when
// miss_get_vendor returns no usable init_string servers. They answer 0x20 on
// 32100 and keep working when a regional init_string is empty or stale.
var FallbackServers = []string{
	"47.236.156.107",
	"47.88.30.183",
	"47.88.30.225",
}

// cs2InitLUT is the fixed 54-byte obfuscation table of the init_string
// format (the same table every PPPP/CS2 implementation carries; it is a
// format constant, not a device or session key).
var cs2InitLUT = [54]byte{
	0x49, 0x59, 0x43, 0x3d, 0xb5, 0xbf, 0x6d, 0xa3, 0x47, 0x53,
	0x4f, 0x61, 0x65, 0xe3, 0x71, 0xe9, 0x67, 0x7f, 0x02, 0x03,
	0x0b, 0xad, 0xb3, 0x89, 0x2b, 0x2f, 0x35, 0xc1, 0x6b, 0x8b,
	0x95, 0x97, 0x11, 0xe5, 0xa7, 0x0d, 0xef, 0xf1, 0x05, 0x07,
	0x83, 0xfb, 0x9d, 0x3b, 0xc5, 0xc7, 0x13, 0x17, 0x1d, 0x1f,
	0x25, 0x29, 0xd3, 0xdf,
}

// DecodeInitString turns miss_get_vendor's vendor_params.init_string into the
// rendezvous server IP list. The format is "A".."P" nibbles, XORed with the
// fixed table and with the running XOR of all previous output bytes; an
// optional ":name" suffix is not part of the data.
func DecodeInitString(s string) ([]string, error) {
	if i := strings.IndexByte(s, ':'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if len(s) < 2 || len(s)%2 != 0 {
		return nil, fmt.Errorf("cs2: init_string length %d", len(s))
	}

	out := make([]byte, len(s)/2)
	for i := range out {
		var z byte = 0x39
		for j := 0; j < i; j++ {
			z ^= out[j]
		}
		hi := s[i*2] - 'A'
		lo := s[i*2+1] - 'A'
		if hi > 15 || lo > 15 {
			return nil, fmt.Errorf("cs2: init_string: bad char at %d", i*2)
		}
		out[i] = z ^ cs2InitLUT[i%len(cs2InitLUT)] ^ (hi<<4 | lo)
	}

	var servers []string
	for _, part := range strings.Split(string(out), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		ip := net.ParseIP(part)
		if ip == nil || ip.To4() == nil || ip.IsLoopback() || ip.IsUnspecified() {
			continue
		}
		servers = append(servers, part)
	}
	if len(servers) == 0 {
		return nil, errors.New("cs2: init_string has no usable servers")
	}
	return servers, nil
}

// DialServers connects through the CS2 P2P servers. Cloud mode is UDP only:
// TCP would need a simultaneous TCP open from both NATed sides, which neither
// side implements.
//
// raceRelay=true starts the relay handshake and the UDP punch at the same time
// and returns whichever path first proves it has the camera (relay: 0x84 from
// the session, punch: 0x42 straight from the camera). Remote playback uses
// this: relay does not depend on either side being punchable, while a working
// punch is usually faster. The losing handshake is cancelled and its socket
// closed as soon as the winner returns.
func DialServers(p2pID string, servers []string, transport string, raceRelay bool) (*Conn, error) {
	if transport == "tcp" {
		return nil, errors.New("cs2: cloud mode does not support tcp")
	}
	if !raceRelay {
		// Cameras sleep and re-register with a fresh NAT mapping, so a single
		// 20s window misses often enough to feel random. Give it one more clean
		// attempt on a new socket before reporting failure.
		conn, err := serversHandshake(p2pID, servers, nil)
		if err != nil {
			debugCloudf("cloud retry after: %v", err)
			time.Sleep(900 * time.Millisecond)
			conn, err = serversHandshake(p2pID, servers, nil)
			if err != nil {
				return nil, err
			}
		}
		return newConn(conn), nil
	}
	return dialRace(p2pID, servers)
}

type dialResult struct {
	conn net.Conn
	err  error
	via  string
}

// dialRace runs relay and punch concurrently. Both paths end only when the
// camera has answered (relay 0x84 / punch 0x42), so the first success is a
// usable session, not just an allocated relay port.
func dialRace(p2pID string, servers []string) (*Conn, error) {
	results := make(chan dialResult, 2)
	stop := make(chan struct{})
	var stopOnce sync.Once
	cancel := func() { stopOnce.Do(func() { close(stop) }) }

	go func() {
		conn, err := relayHandshake(p2pID, servers, stop)
		results <- dialResult{conn: conn, err: err, via: "relay"}
	}()
	go func() {
		conn, err := serversHandshake(p2pID, servers, stop)
		results <- dialResult{conn: conn, err: err, via: "punch"}
	}()

	var firstErr error
	for got := 1; got <= 2; got++ {
		r := <-results
		if r.err == nil {
			cancel()
			if got == 1 {
				// The loser is still winding down; close it when it returns so
				// its UDP socket and goroutines do not linger for the full
				// 15-20s handshake budget.
				go func() {
					other := <-results
					if other.conn != nil {
						_ = other.conn.Close()
					}
				}()
			}
			debugCloudf("cloud dial: %s won", r.via)
			return newConn(r.conn), nil
		}
		if firstErr == nil {
			firstErr = r.err
		} else {
			firstErr = fmt.Errorf("%v; %v", firstErr, r.err)
		}
	}
	return nil, firstErr
}

// p2pIDBlock packs "PREFIX-123456-CHECK" into the 20-byte device block used by
// 0x20 and 0x41: 8-byte prefix, uint32 BE serial, 8-byte check.
func p2pIDBlock(p2pID string) ([]byte, error) {
	parts := strings.Split(p2pID, "-")
	if len(parts) != 3 {
		return nil, fmt.Errorf("cs2: bad p2p_id %q", p2pID)
	}
	prefix, serial, check := parts[0], parts[1], parts[2]
	if len(prefix) == 0 || len(prefix) > 8 || len(check) == 0 || len(check) > 8 {
		return nil, fmt.Errorf("cs2: bad p2p_id %q", p2pID)
	}
	n, err := strconv.ParseUint(serial, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("cs2: bad p2p_id serial %q", serial)
	}
	block := make([]byte, 20)
	copy(block[0:8], prefix)
	binary.BigEndian.PutUint32(block[8:12], uint32(n))
	copy(block[12:20], check)
	return block, nil
}

// buildP2PReq: 4-byte header + 20-byte device block + 16-byte client sockaddr.
// The camera validates the address against the source it sees later, so it must
// be a real sockaddr (family BE, port LE, IPv4 reversed), not a timestamp.
func buildP2PReq(block []byte, localIP net.IP, localPort uint16) []byte {
	payload := make([]byte, 36)
	copy(payload, block)
	v4 := localIP.To4()
	if v4 != nil {
		payload[21] = 0x02 // AF_INET, big-endian
		binary.LittleEndian.PutUint16(payload[22:24], localPort)
		payload[24], payload[25], payload[26], payload[27] = v4[3], v4[2], v4[1], v4[0]
	}
	msg := make([]byte, 4+len(payload))
	msg[0] = magic
	msg[1] = msgP2PReq
	binary.BigEndian.PutUint16(msg[2:4], uint16(len(payload)))
	copy(msg[4:], payload)
	return msg
}

// buildPunch: 0x41 carrying the device block; the cloud variant rejects the
// empty 4-byte punch used on the LAN.
func buildPunch(block []byte) []byte {
	msg := make([]byte, 4+len(block))
	msg[0] = magic
	msg[1] = msgPunchPkt
	binary.BigEndian.PutUint16(msg[2:4], uint16(len(block)))
	copy(msg[4:], block)
	return msg
}

func parseSockaddr(b []byte) *net.UDPAddr {
	if len(b) < 8 {
		return nil
	}
	port := binary.LittleEndian.Uint16(b[2:4])
	ip := net.IPv4(b[7], b[6], b[5], b[4])
	addr := &net.UDPAddr{IP: ip, Port: int(port)}
	if addr.Port == 0 || ip.IsUnspecified() {
		return nil
	}
	return addr
}

// parseTCPOffer reads the TCP endpoint out of a 0x43 frame: the frame carries
// the device block and then a sockaddr at whole-frame offset 24.
func parseTCPOffer(b []byte, src *net.UDPAddr) *net.UDPAddr {
	if len(b) < 32 {
		return nil
	}
	port := binary.LittleEndian.Uint16(b[26:28])
	ip := net.IPv4(b[31], b[30], b[29], b[28])
	if port == 0 || ip.IsUnspecified() {
		return nil
	}
	if ip.IsLoopback() {
		ip = src.IP
	}
	return &net.UDPAddr{IP: ip, Port: int(port)}
}

func detectOutboundIP(dest string) net.IP {
	conn, err := net.Dial("udp", net.JoinHostPort(dest, "1"))
	if err != nil {
		return nil
	}
	defer conn.Close()
	if u, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return u.IP
	}
	return nil
}

// pickLocalIP finds the address the camera should see in our sockaddr. Prefer
// the source address the OS itself uses to reach the rendezvous server: on a
// machine with several adapters (VPN, VMware/VirtualBox, WSL, Hyper-V) the
// first RFC1918 address we find is easily a virtual NIC with no route to the
// internet. Relay sockets bound to that address never get a hello ack, and
// punches that advertise it are dropped by the camera. Only when the OS picks
// a proxy TUN (Clash and friends use 198.18.0.0/15) do we fall back to
// enumerating real RFC1918 addresses, because the TUN address is fake.
func pickLocalIP(fallback string) net.IP {
	if ip := detectOutboundIP(fallback); usableLocalIP(ip) {
		return ip.To4()
	}
	var best net.IP
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				ipnet, ok := a.(*net.IPNet)
				if !ok {
					continue
				}
				ip := ipnet.IP.To4()
				if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
					continue
				}
				if ip[0] == 198 && (ip[1] == 18 || ip[1] == 19) {
					continue // benchmarking range, usually a proxy TUN
				}
				if !(ip[0] == 10 || (ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31) || (ip[0] == 192 && ip[1] == 168)) {
					continue
				}
				if best == nil || (ip[0] == 192 && best[0] != 192) || (ip[0] == 10 && best[0] == 172) {
					best = ip
				}
			}
		}
	}
	if best != nil {
		return best
	}
	return net.IPv4zero
}

// usableLocalIP reports whether ip can be handed out as our local address.
// Loopback, link-local and proxy TUN (198.18/15) addresses are all useless to
// a camera.
func usableLocalIP(ip net.IP) bool {
	ip = ip.To4()
	if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
		return false
	}
	return !(ip[0] == 198 && (ip[1] == 18 || ip[1] == 19))
}

// punchable skips addresses that cannot be the camera. Private candidates are
// only punched when they sit in our own subnet: otherwise they are the camera's
// home LAN address, and sending to it here would just hit an unrelated device.
func punchable(localIP net.IP, addr *net.UDPAddr) bool {
	ip := addr.IP.To4()
	if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	if ip[0] == 169 && ip[1] == 254 { // link-local
		return false
	}
	if !(ip[0] == 10 || (ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31) || (ip[0] == 192 && ip[1] == 168)) {
		return true
	}
	l := localIP.To4()
	return l != nil && l[0] == ip[0] && l[1] == ip[1] && l[2] == ip[2]
}

// Punching budget. The phone app keeps at it long after the first few seconds,
// because on cellular / CGNAT the camera's mapping often only answers late.
const (
	punchWindow = 20 * time.Second
	punchSweep  = 6
)

func serversHandshake(p2pID string, servers []string, stop <-chan struct{}) (net.Conn, error) {
	if len(servers) == 0 {
		return nil, errors.New("cs2: cloud: no p2p servers")
	}
	if dialStopped(stop) {
		return nil, errDialCancelled
	}
	block, err := p2pIDBlock(p2pID)
	if err != nil {
		return nil, err
	}

	udp, err := net.ListenUDP("udp", nil)
	if err != nil {
		return nil, err
	}

	localPort := uint16(0)
	if la, ok := udp.LocalAddr().(*net.UDPAddr); ok {
		localPort = uint16(la.Port)
	}
	localIP := pickLocalIP(servers[0])
	if localIP == nil {
		localIP = net.IPv4zero
	}

	serverAddrs := make([]*net.UDPAddr, 0, len(servers))
	for _, s := range servers {
		if addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(s, strconv.Itoa(portP2PServer))); err == nil {
			serverAddrs = append(serverAddrs, addr)
		}
	}
	if len(serverAddrs) == 0 {
		_ = udp.Close()
		return nil, errors.New("cs2: cloud: no servers resolved")
	}

	req := buildP2PReq(block, localIP, localPort)
	punch := buildPunch(block)
	// 0x00 is the STUN-style query: the server answers 0x01 with the public
	// mapping our socket has on its side. The 0xF9 auth block wants that public
	// address in its WAN slot - with a private address there the camera treats
	// the punch as coming from somewhere else and stays silent.
	ping := []byte{magic, 0x00, 0x00, 0x00}
	sessionID := uint32(time.Now().UnixNano() & 0xffff)
	var wanIP net.IP
	var wanPort uint16
	auth := buildCloudAuth(block, localIP, localPort, nil, nil, 0, sessionID, 0)
	for _, sa := range serverAddrs {
		_, _ = udp.WriteToUDP(ping, sa)
	}
	debugCloudf("start id=%s local=%s:%d servers=%v", p2pID, localIP, localPort, servers)

	var candidates []*net.UDPAddr
	seen := map[string]bool{}
	var lastStatus uint32
	statusFrom := ""
	var tcpAddr *net.UDPAddr
	var grace time.Time

	buf := make([]byte, 1500)
	// The wallet-sized client (phone app) keeps punching far longer than we used
	// to: on cellular and on CGNAT the first replies routinely arrive after ten
	// seconds. Eight seconds was cutting real users off while the camera was
	// still waking up.
	deadline := time.Now().Add(punchWindow)
	nextReq := time.Now()
	nextAuth := time.Now()
	nextPunch := time.Now()

	for time.Now().Before(deadline) {
		if dialStopped(stop) {
			_ = udp.Close()
			return nil, errDialCancelled
		}
		// The camera's NAT port drifts between wake-ups, and the port in 0x40 is
		// only the mapping it had at that instant. Sweep wider than the phone app
		// does (±3): CGNAT gateways here hand out ports several units apart.
		if time.Now().After(nextPunch) && len(candidates) > 0 {
			for _, c := range candidates {
				for dp := -punchSweep; dp <= punchSweep; dp++ {
					if c.Port+dp <= 0 {
						continue
					}
					_, _ = udp.WriteToUDP(punch, &net.UDPAddr{IP: c.IP, Port: c.Port + dp})
				}
			}
			nextPunch = time.Now().Add(300 * time.Millisecond)
		}
		if time.Now().After(nextReq) {
			for _, sa := range serverAddrs {
				_, _ = udp.WriteToUDP(req, sa)
			}
			nextReq = time.Now().Add(2 * time.Second)
		}
		// The auth block travels with the address query, otherwise the server
		// knows where the camera is but the camera never learns about us.
		if time.Now().After(nextAuth) {
			for _, sa := range serverAddrs {
				_, _ = udp.WriteToUDP(auth, sa)
			}
			nextAuth = time.Now().Add(2 * time.Second)
		}

		_ = udp.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		n, src, err := udp.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			_ = udp.Close()
			return nil, fmt.Errorf("cs2: cloud: read: %w", err)
		}
		if n < 4 || buf[0] != magic {
			continue
		}

		switch buf[1] {
		case msgMissSetup:
			// The camera can ask us to confirm the punch session with the same
			// 0x28 link-setup request the relay path receives. Without the reply
			// it keeps sending the request and never opens the media path.
			if out, ok := buildPunchSetupReply(buf[:n], localIP, localPort); ok {
				_, _ = udp.WriteToUDP(out, src)
				debugCloudf("0x28 setup reply to %s", src)
			}
		case 0x01:
			if n >= 12 {
				wanPort = binary.LittleEndian.Uint16(buf[6:8])
				wanIP = net.IPv4(buf[11], buf[10], buf[9], buf[8])
				debugCloudf("0x01 wan=%s:%d", wanIP, wanPort)
				auth = buildCloudAuth(block, localIP, localPort, nil, wanIP, wanPort, sessionID, 0)
				for _, sa := range serverAddrs {
					_, _ = udp.WriteToUDP(auth, sa)
				}
			}
		case msgP2PReqAck:
			if n >= 8 {
				lastStatus = binary.BigEndian.Uint32(buf[4:8])
				statusFrom = src.IP.String()
				debugCloudf("0x21 status=%08x from=%s", lastStatus, statusFrom)
			}
		case msgPunchTo:
			// The payload can hold two sockaddrs: the camera's LAN address first,
			// its public mapping second (the app punches whichever it can use).
			debugCloudf("0x40 from=%s raw=%x", src, buf[:min(n, 24)])
			for off := 4; off+8 <= n && off <= 12; off += 8 {
				addr := parseSockaddr(buf[off : off+8])
				if addr == nil || seen[addr.String()] || !punchable(localIP, addr) {
					continue
				}
				seen[addr.String()] = true
				candidates = append(candidates, addr)
				_, _ = udp.WriteToUDP(punch, addr)
			}
		case msgPunchPkt:
			// Camera echoes our punch: echo it back like the app does. This
			// keeps the channel in UDP mode and the camera answers 0x42.
			debugCloudf("0x41 echo from=%s", src)
			_, _ = udp.WriteToUDP(punch, src)
		case msgP2PRdyUDP:
			debugCloudf("ready udp from=%s", src)
			if dialStopped(stop) {
				_ = udp.Close()
				return nil, errDialCancelled
			}
			c := &udpConn{UDPConn: udp, addr: src}
			_ = udp.SetReadDeadline(time.Time{})
			return c, nil
		case msgP2PRdyTCP:
			// The camera offers TCP as well (it sees us on the same LAN or
			// NAT allows it). Stay on UDP if it follows up with 0x42; keep the
			// TCP address as a fallback.
			debugCloudf("ready tcp from=%s raw=%x", src, buf[:min(n, 40)])
			if tcpAddr == nil {
				tcpAddr = parseTCPOffer(buf[:n], src)
			}
			_, _ = udp.WriteToUDP(punch, src)
			if grace.IsZero() {
				grace = time.Now().Add(3 * time.Second)
			}
		}

		if !grace.IsZero() && time.Now().After(grace) {
			break
		}
	}

	_ = udp.Close()

	if tcpAddr != nil {
		if dialStopped(stop) {
			return nil, errDialCancelled
		}
		conn, err := newTCPConn(tcpAddr.String())
		if err == nil {
			debugCloudf("tcp fallback ok %s", tcpAddr)
			return conn, nil
		}
		return nil, fmt.Errorf("cs2: cloud: tcp dial %s: %w", tcpAddr, err)
	}

	if len(candidates) == 0 {
		if lastStatus != 0 {
			return nil, fmt.Errorf("cs2: cloud: no device at servers (status %08x from %s)", lastStatus, statusFrom)
		}
		return nil, errors.New("cs2: cloud: no servers answered (camera offline or udp blocked)")
	}
	var list []string
	for _, c := range candidates {
		list = append(list, c.String())
	}
	return nil, fmt.Errorf("cs2: cloud: punch timeout (tried %s)", strings.Join(list, " "))
}

// buildPunchSetupReply mirrors the 0x28 link-setup answer the relay session
// sends. The camera puts its public mapping in the request at payload 40; the
// reply carries our local address at 64 and that public mapping at 80.
func buildPunchSetupReply(pkt []byte, localIP net.IP, localPort uint16) ([]byte, bool) {
	if len(pkt) < 4+88 {
		return nil, false
	}
	req := pkt[4:]
	if req[0] != 0xA1 || req[1] != 0x01 {
		return nil, false
	}
	out := make([]byte, len(pkt))
	copy(out, pkt)
	out[5] = 0x02
	copy(out[4+56:4+60], []byte{0xFE, 0xFF, 0xFF, 0xFF})
	for i := 0; i < 4; i++ {
		out[4+60+i] = req[4+3-i]
	}
	out[4+64], out[4+65] = 0x00, 0x02
	binary.LittleEndian.PutUint16(out[4+66:4+68], localPort)
	if v4 := localIP.To4(); v4 != nil {
		out[4+68], out[4+69], out[4+70], out[4+71] = v4[3], v4[2], v4[1], v4[0]
	}
	for i := 4 + 72; i < 4+80; i++ {
		out[i] = 0
	}
	out[4+80], out[4+81] = 0x02, 0x00
	out[4+82] = req[40+3]
	out[4+83] = req[40+2]
	copy(out[4+84:4+88], []byte{req[40+7], req[40+6], req[40+5], req[40+4]})
	return out, true
}
