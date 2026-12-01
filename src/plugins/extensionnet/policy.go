// Package extensionnet 负责部署扩展的出站网络授权与传输。
package extensionnet

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/networktarget"
)

// Policy 由部署者授予。每项只允许指定协议的精确目标。
type Policy struct {
	HTTP      []string `yaml:"http,omitempty" json:"http,omitempty"`
	WebSocket []string `yaml:"websocket,omitempty" json:"websocket,omitempty"`
	TCP       []string `yaml:"tcp,omitempty" json:"tcp,omitempty"`
	UDP       []string `yaml:"udp,omitempty" json:"udp,omitempty"`
}

func (p Policy) targets(protocol string) []string {
	switch protocol {
	case "http":
		return p.HTTP
	case "websocket":
		return p.WebSocket
	case "tcp":
		return p.TCP
	case "udp":
		return p.UDP
	}
	return nil
}

func (p Policy) Validate() error {
	for _, protocol := range []string{"http", "websocket", "tcp", "udp"} {
		seen := make(map[string]bool)
		targets := p.targets(protocol)
		if len(targets) > 64 {
			return fmt.Errorf("too many extension network grants")
		}
		for _, target := range targets {
			key, err := targetKey(protocol, target, true)
			if err != nil || seen[key] {
				return fmt.Errorf("invalid or duplicate %s extension network grant", protocol)
			}
			seen[key] = true
		}
	}
	return nil
}

func targetKey(protocol, target string, scope bool) (string, error) {
	invalid := fmt.Errorf("invalid extension network target")
	if len(target) == 0 || len(target) > 8192 {
		return "", invalid
	}
	var host, port, scheme string
	switch protocol {
	case "http", "websocket":
		u, err := url.Parse(target)
		if err != nil || u.User != nil || u.Opaque != "" || u.Fragment != "" || u.Host == "" || strings.HasSuffix(u.Host, ":") {
			return "", invalid
		}
		if scope && (u.EscapedPath() != "" && u.EscapedPath() != "/" || u.RawQuery != "" || u.ForceQuery) {
			return "", invalid
		}
		scheme = u.Scheme
		if protocol == "http" && scheme != "http" && scheme != "https" || protocol == "websocket" && scheme != "ws" && scheme != "wss" {
			return "", invalid
		}
		host, port = u.Hostname(), u.Port()
		if port == "" {
			port = "80"
			if scheme == "https" || scheme == "wss" {
				port = "443"
			}
		}
	case "tcp", "udp":
		var err error
		host, port, err = net.SplitHostPort(target)
		if err != nil {
			return "", invalid
		}
	default:
		return "", invalid
	}
	host = strings.ToLower(host)
	if !validHost(host) {
		return "", invalid
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return "", invalid
	}
	return scheme + "/" + net.JoinHostPort(host, port), nil
}

func validHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == "" && !ip.IsMulticast() && !ip.IsUnspecified()
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// 域名只拨号到已解析的公网地址；访问本地网络须在授权中直接指定 IP。
func dialTarget(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: 8 * time.Second}
	if _, err = netip.ParseAddr(host); err == nil {
		return dialer.DialContext(ctx, network, address)
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		ip = ip.Unmap()
		if networktarget.Public(ip) {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
		}
	}
	return nil, fmt.Errorf("no permitted address available")
}
