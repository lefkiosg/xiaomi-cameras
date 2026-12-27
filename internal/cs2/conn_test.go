package cs2

import (
	"net"
	"testing"
	"testing/synctest"
	"time"
)

func TestUniqueLANSource(t *testing.T) {
	target := net.ParseIP("192.168.2.3")
	lan := &net.IPNet{IP: net.IPv4(192, 168, 2, 6).To4(), Mask: net.CIDRMask(24, 32)}
	vpn := &net.IPNet{IP: net.IPv4(198, 18, 0, 1), Mask: net.CIDRMask(15, 32)}
	second := &net.IPNet{IP: net.IPv4(192, 168, 2, 100), Mask: net.CIDRMask(24, 32)}
	if got := uniqueLANSource(target, []net.Addr{vpn, lan}); !got.Equal(lan.IP) {
		t.Fatalf("got %v instead of the unique on-link source", got)
	}
	for _, addrs := range [][]net.Addr{{vpn}, {lan, second}} {
		if got := uniqueLANSource(target, addrs); got != nil {
			t.Fatalf("expected system routing, got %v", got)
		}
	}
}

func TestLANDiscoveryBudget(t *testing.T) {
	for _, tc := range []struct {
		name, fallbackID string
		budget           time.Duration
	}{
		{"no fallback", "", 5 * time.Second},
		{"invalid ID", "invalid", 5 * time.Second},
		{"quick", "TEST-1-CHECK", 1200 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			peer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			start := time.Now()
			_, err = handshake(peer.LocalAddr().String(), "udp", tc.fallbackID)
			if e, ok := err.(net.Error); !ok || !e.Timeout() {
				t.Fatalf("expected a silent peer timeout, got %v", err)
			}
			if elapsed := time.Since(start); elapsed < tc.budget-50*time.Millisecond || elapsed > tc.budget+time.Second {
				t.Fatalf("elapsed %s, expected %s", elapsed, tc.budget)
			}
			if tc.budget < 5*time.Second {
				// Even in the short window a lost first packet can be retried twice.
				_ = peer.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
				for range 3 {
					var pkt [4]byte
					if _, _, err := peer.ReadFromUDP(pkt[:]); err != nil || pkt[1] != msgLanSearch {
						t.Fatalf("missing discovery probe: %v", err)
					}
				}
			}
		})
	}
}

func TestLANReplyFromNewPort(t *testing.T) {
	// udp4 returns a four-byte peer IP, net.ParseIP returns a mapped IPv4.
	listen := func() *net.UDPConn {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	discovery, session, client := listen(), listen(), listen()
	dest := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: discovery.LocalAddr().(*net.UDPAddr).Port}
	c := &udpConn{UDPConn: client, addr: dest}
	reply := make([]byte, 24)
	reply[0], reply[1], reply[3] = magic, msgPunchPkt, 20
	if _, err := session.WriteToUDP(reply, client.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	_, err := c.writeUntil([]byte{magic, msgLanSearch, 0, 0}, time.Now().Add(time.Second), time.Second,
		func(res []byte) bool { return res[1] == msgPunchPkt })
	if err != nil || c.RemoteAddr().String() != session.LocalAddr().String() {
		t.Fatalf("failed to follow IPv4 session endpoint: %v", err)
	}
}

func TestUDPHeartbeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		local, peer := net.Pipe()
		defer local.Close()
		defer peer.Close()
		_ = peer.SetDeadline(time.Now().Add(3 * time.Second))
		newConn(local)
		expect := func(kind byte) {
			t.Helper()
			var reply [10]byte
			if _, err := peer.Read(reply[:]); err != nil || reply[1] != kind {
				t.Fatalf("expected %x, got %x, err=%v", kind, reply, err)
			}
		}
		for seq := range 3 {
			if seq == 2 {
				time.Sleep(time.Second)
			}
			if _, err := peer.Write([]byte{magic, msgDrw, 0, 4, magicDrw, 2, 0, byte(seq)}); err != nil {
				t.Fatal(err)
			}
			if seq != 1 {
				expect(msgPing)
			}
			expect(msgDrwAck)
		}
	})
}
