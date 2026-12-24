package config

import (
	"errors"
	"net"
	"testing"
)

func TestVirtualLANIPsAllowedAndPublicStillRejected(t *testing.T) {
	allowed := []string{
		"127.0.0.1",
		"192.168.1.100",
		"10.0.0.8",
		"172.16.5.2",
		"169.254.1.2",
		"26.12.34.56",   // Radmin / 26 段
		"25.12.34.56",   // Hamachi / 25 段
		"100.64.12.34",  // Tailscale / 蒲公英 / EasyTier (CGNAT)
		"100.127.255.1", // CGNAT 上界
		"198.18.0.10",   // TUN / 虚拟网卡
		"198.19.255.10", // 198.18.0.0/15 上界
	}
	for _, raw := range allowed {
		ip := net.ParseIP(raw)
		if !IsLocalOrLANIP(ip) {
			t.Fatalf("IsLocalOrLANIP(%s) = false, want true", raw)
		}
		if err := CheckLocalOrLANHost("gateway.advertise_host", raw); err != nil {
			t.Fatalf("CheckLocalOrLANHost(%s) unexpected error: %v", raw, err)
		}
		if err := CheckListenBindHost("gateway.login_addr", net.JoinHostPort(raw, "26")); err != nil {
			t.Fatalf("CheckListenBindHost(%s:26) unexpected error: %v", raw, err)
		}
		if !IsLocalOrLANAddr(&net.TCPAddr{IP: ip, Port: 26}) {
			t.Fatalf("IsLocalOrLANAddr(%s:26) = false, want true", raw)
		}
	}

	// 允许自定义 26 端口监听通配地址
	for _, bindAddr := range []string{":26", "0.0.0.0:26", "26.12.34.56:26", "100.64.1.2:26"} {
		if err := CheckListenBindHost("gateway.login_addr", bindAddr); err != nil {
			t.Fatalf("CheckListenBindHost(%q) failed: %v", bindAddr, err)
		}
	}

	rejected := []string{
		"8.8.8.8",
		"1.1.1.1",
		"27.0.0.1",
		"100.63.255.254",
		"100.128.0.1",
		"198.20.0.1",
		"203.0.113.10",
	}
	for _, raw := range rejected {
		ip := net.ParseIP(raw)
		if IsLocalOrLANIP(ip) {
			t.Fatalf("IsLocalOrLANIP(%s) = true, want false", raw)
		}
		if err := CheckLocalOrLANHost("gateway.advertise_host", raw); !errors.Is(err, ErrPublicHostForbidden) {
			t.Fatalf("CheckLocalOrLANHost(%s) err=%v, want ErrPublicHostForbidden", raw, err)
		}
	}
}

func TestLocalOnlyListenerAcceptsVirtualLANPeers(t *testing.T) {
	pubConn := &fakeConn{remote: &net.TCPAddr{IP: net.ParseIP("8.8.8.8"), Port: 50001}}
	radminConn := &fakeConn{remote: &net.TCPAddr{IP: net.ParseIP("26.10.20.30"), Port: 50002}}
	tailscaleConn := &fakeConn{remote: &net.TCPAddr{IP: net.ParseIP("100.64.5.6"), Port: 50003}}

	ln := WrapLocalOnlyListener(&fakeListener{conns: []*fakeConn{pubConn, radminConn, tailscaleConn}}, nil, "gateway.login")

	c1, err := ln.Accept()
	if err != nil || c1 != radminConn || !pubConn.closed {
		t.Fatalf("expected radminConn after dropping public peer, got c=%v closed=%v err=%v", c1, pubConn.closed, err)
	}
	c2, err := ln.Accept()
	if err != nil || c2 != tailscaleConn {
		t.Fatalf("expected tailscaleConn, got c=%v err=%v", c2, err)
	}
}
