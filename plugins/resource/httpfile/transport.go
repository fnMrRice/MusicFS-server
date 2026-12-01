package httpfile

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/networktarget"
)

func newTransport() *http.Transport {
	return &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DialContext: (&net.Dialer{Timeout: 8 * time.Second}).DialContext, TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 12 * time.Second, MaxResponseHeaderBytes: 32 << 10, MaxIdleConns: 16, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second, DisableCompression: true}
}

var publicTransport = func() *http.Transport {
	t := newTransport()
	t.DialContext = publicDial
	return t
}()
var configuredTransport = newTransport()

// 解析结果全部为公网地址后直接拨号选中的 IP，避免二次解析改变目标。
func publicDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || (port != "80" && port != "443") {
		return nil, accessDenied()
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, accessDenied()
	}
	for _, ip := range ips {
		if !networktarget.Public(ip) {
			return nil, accessDenied()
		}
	}
	for _, ip := range ips {
		var conn net.Conn
		conn, err = (&net.Dialer{Timeout: 8 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, err
}
