package config

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
)

// ErrPublicHostForbidden 表示配置或连接使用了公网地址或公网域名。
var ErrPublicHostForbidden = errors.New("本项目仅限本地或局域网游玩，禁止架设到公网")

var (
	virtualLANRadminCIDR  = mustCIDR("26.0.0.0/8")    // Radmin VPN 等虚拟局域网常用 26 段
	virtualLANHamachiCIDR = mustCIDR("25.0.0.0/8")    // Hamachi 等虚拟局域网
	virtualLANCGNATCIDR   = mustCIDR("100.64.0.0/10") // Tailscale / ZeroTier / 蒲公英 / EasyTier 等常见组网段
	virtualLANTUNCIDR     = mustCIDR("198.18.0.0/15") // 虚拟网卡 / TUN 隧道网段
)

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

// IsVirtualLANIP 判断 IPv4 地址是否属于主流虚拟局域网组网段（26.x / 25.x / 100.64.x / 198.18.x）。
func IsVirtualLANIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	return virtualLANRadminCIDR.Contains(v4) ||
		virtualLANHamachiCIDR.Contains(v4) ||
		virtualLANCGNATCIDR.Contains(v4) ||
		virtualLANTUNCIDR.Contains(v4)
}

// IsLocalOrLANIP 判断 IP 是否属于本机回环、私网（RFC 1918 / RFC 4193）、链路本地单播或虚拟局域网组网段。
func IsLocalOrLANIP(ip net.IP) bool {
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || IsVirtualLANIP(ip))
}

// CheckLocalOrLANHost 校验对外通告的主机（如 advertise_host）只能是 localhost 或本机/局域网/虚拟局域网 IP。
func CheckLocalOrLANHost(field, host string) error {
	h := strings.Trim(strings.TrimSpace(host), "[]")
	if h == "" {
		return fmt.Errorf("%w: %s 不能为空", ErrPublicHostForbidden, field)
	}
	if strings.EqualFold(h, "localhost") || strings.EqualFold(h, "auto") {
		return nil
	}
	ip := net.ParseIP(h)
	if ip == nil {
		return fmt.Errorf("%w: %s=%q 必须为 localhost 或本机/局域网/虚拟局域网 IP（127.x / 10.x / 172.16-31.x / 192.168.x / 26.x / 25.x / 100.64.x）", ErrPublicHostForbidden, field, host)
	}
	if !IsLocalOrLANIP(ip) {
		return fmt.Errorf("%w: %s=%q 为公网或非局域网地址", ErrPublicHostForbidden, field, host)
	}
	return nil
}

// CheckListenBindHost 校验服务监听地址：允许本机通配地址（如 :443 / 0.0.0.0:443 / [::]:443）、
// localhost 与本机/局域网内网 IP；公网 IP 与公网域名一律拒绝。
func CheckListenBindHost(field, addr string) error {
	trimmed := strings.TrimSpace(addr)
	host, _, err := net.SplitHostPort(trimmed)
	if err != nil {
		host = trimmed
	}
	h := strings.Trim(strings.TrimSpace(host), "[]")
	if h == "" || h == "0.0.0.0" || h == "::" || strings.EqualFold(h, "localhost") {
		return nil
	}
	ip := net.ParseIP(h)
	if ip == nil || !IsLocalOrLANIP(ip) {
		return fmt.Errorf("%w: %s=%q 禁止绑定公网地址或域名", ErrPublicHostForbidden, field, addr)
	}
	return nil
}

// IsLocalOrLANAddr 判断网络对端地址是否来自本机回环或局域网内网。
func IsLocalOrLANAddr(addr net.Addr) bool {
	if addr == nil {
		return false
	}
	switch a := addr.(type) {
	case *net.TCPAddr:
		return IsLocalOrLANIP(a.IP)
	case *net.UDPAddr:
		return IsLocalOrLANIP(a.IP)
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		host = addr.String()
	}
	return IsLocalOrLANIP(net.ParseIP(strings.Trim(host, "[]")))
}

// LocalLANIPs 返回本机当前可用网卡（含虚拟局域网适配器）的内网与虚拟组网 IPv4 地址，
// 按常规物理局域网优先（192.168.x → 10.x → 172.16-31.x → 26.x → 100.64.x → 25.x → 198.18.x）排序。
func LocalLANIPs() []net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := make(map[string]struct{})
	var out []net.IP
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil {
				continue
			}
			v4 := ip.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() || !IsLocalOrLANIP(v4) {
				continue
			}
			key := v4.String()
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, v4)
		}
	}
	rank := func(ip net.IP) int {
		v4 := ip.To4()
		if v4 == nil {
			return 9
		}
		switch {
		case v4[0] == 192 && v4[1] == 168:
			return 0
		case v4[0] == 10:
			return 1
		case v4.IsPrivate():
			return 2
		case virtualLANRadminCIDR.Contains(v4):
			return 3
		case virtualLANCGNATCIDR.Contains(v4):
			return 4
		case virtualLANHamachiCIDR.Contains(v4):
			return 5
		default:
			return 6
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := rank(out[i]), rank(out[j])
		if ri != rj {
			return ri < rj
		}
		return out[i].String() < out[j].String()
	})
	return out
}

// PrimaryLANIP 返回首选局域网内网 IPv4 字符串；未检测到时返回空串。
func PrimaryLANIP() string {
	ips := LocalLANIPs()
	if len(ips) == 0 {
		return ""
	}
	return ips[0].String()
}

type warnLogger interface {
	Warn(msg string, args ...any)
}

type localOnlyListener struct {
	net.Listener
	log     warnLogger
	service string
}

// WrapLocalOnlyListener 在 listener 层拦截公网连接：仅放行本机与局域网私网来源 IP。
func WrapLocalOnlyListener(ln net.Listener, log warnLogger, service string) net.Listener {
	if ln == nil {
		return nil
	}
	return &localOnlyListener{Listener: ln, log: log, service: service}
}

func (l *localOnlyListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if IsLocalOrLANAddr(conn.RemoteAddr()) {
			return conn, nil
		}
		if l.log != nil {
			remote := ""
			if conn.RemoteAddr() != nil {
				remote = conn.RemoteAddr().String()
			}
			l.log.Warn("拒绝公网连接（本项目仅限本地或局域网游玩）", "service", l.service, "remote", remote)
		}
		_ = conn.Close()
	}
}
