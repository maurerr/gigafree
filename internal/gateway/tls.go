package gateway

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"time"

	utls "github.com/refraction-networking/utls"
)

// DefaultProxy is the vendor's HTTPS CONNECT proxy used by the desktop client
// for gateway traffic. Model endpoints admit requests arriving through this
// transport with a BoringSSL-shaped TLS ClientHello; direct connections from
// non-client TLS stacks are refused with client_request_not_allowed.
const DefaultProxy = "https://proxy.multitool.works:8443"

// clientHelloSpec mirrors the compact BoringSSL ClientHello sent by the
// Electron desktop client: 19 cipher suites, X25519 key share, HTTP/1.1 ALPN,
// TLS 1.3 padding extension bringing the record to 512 bytes.
func clientHelloSpec() utls.ClientHelloSpec {
	return utls.ClientHelloSpec{
		TLSVersMax: utls.VersionTLS13,
		TLSVersMin: utls.VersionTLS12,
		CipherSuites: []uint16{
			utls.TLS_AES_128_GCM_SHA256,
			utls.TLS_AES_256_GCM_SHA384,
			utls.TLS_CHACHA20_POLY1305_SHA256,
			0xc02f, 0xc02b, 0xc030, 0xc02c, 0xc027, 0xcca9, 0xcca8,
			0xc009, 0xc013, 0xc00a, 0xc014, 0x009c, 0x009d, 0x002f, 0x0035,
		},
		CompressionMethods: []byte{0},
		Extensions: []utls.TLSExtension{
			&utls.SNIExtension{},
			&utls.ExtendedMasterSecretExtension{},
			&utls.RenegotiationInfoExtension{Renegotiation: utls.RenegotiateOnceAsClient},
			&utls.SupportedCurvesExtension{Curves: []utls.CurveID{utls.X25519, utls.CurveP256, utls.CurveP384}},
			&utls.SupportedPointsExtension{SupportedPoints: []byte{0}},
			&utls.SessionTicketExtension{},
			&utls.ALPNExtension{AlpnProtocols: []string{"http/1.1"}},
			&utls.SignatureAlgorithmsExtension{SupportedSignatureAlgorithms: []utls.SignatureScheme{
				0x0403, 0x0804, 0x0401, 0x0503, 0x0805, 0x0501, 0x0806, 0x0601, 0x0201,
			}},
			&utls.KeyShareExtension{KeyShares: []utls.KeyShare{{Group: utls.X25519}}},
			&utls.PSKKeyExchangeModesExtension{Modes: []uint8{1}},
			&utls.SupportedVersionsExtension{Versions: []uint16{utls.VersionTLS13, utls.VersionTLS12}},
			&utls.UtlsPaddingExtension{
				GetPaddingLen: func(unpadded int) (int, bool) {
					pad := 512 - unpadded - 4
					if pad < 0 {
						return 0, false
					}
					return pad, true
				},
			},
		},
	}
}

// proxyAddr returns the CONNECT proxy for gateway hosts, or empty for direct.
func (c *Client) proxyAddr() string {
	if c.proxy == "off" {
		return ""
	}
	if c.proxy != "" {
		return strings.TrimRight(strings.TrimSpace(c.proxy), "/")
	}
	// Only vendor gateway hosts go through the vendor proxy; local test servers
	// and custom overrides keep working directly.
	for _, b := range c.bases {
		if strings.HasSuffix(b, ".gigatool.app") || strings.HasSuffix(b, ".multitool.works") {
			return DefaultProxy
		}
	}
	return ""
}

// dialTLSContext builds a TLS connection to the gateway host through the
// vendor CONNECT proxy using the client's BoringSSL handshake.
func (c *Client) dialTLSContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	proxyAddr := c.proxyAddr()
	var raw net.Conn
	if proxyAddr != "" {
		raw, err = c.connectProxy(ctx, proxyAddr, addr)
		if err != nil {
			return nil, err
		}
	} else {
		d := net.Dialer{Timeout: 15 * time.Second}
		raw, err = d.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
	}

	cfg := &utls.Config{
		ServerName: host,
		NextProtos: []string{"http/1.1"},
	}
	u := utls.UClient(raw, cfg, utls.HelloCustom)
	spec := clientHelloSpec()
	if err := u.ApplyPreset(&spec); err != nil {
		raw.Close()
		return nil, err
	}
	if err := u.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	return u, nil
}

// connectProxy opens a CONNECT tunnel through the vendor HTTPS proxy.
func (c *Client) connectProxy(ctx context.Context, proxyAddr, target string) (net.Conn, error) {
	hostPort := proxyAddr
	serverName := ""
	if strings.Contains(proxyAddr, "://") {
		u, err := url.Parse(proxyAddr)
		if err != nil {
			return nil, err
		}
		hostPort = u.Host
		serverName = u.Hostname()
	}
	if serverName == "" {
		var err error
		serverName, _, err = net.SplitHostPort(hostPort)
		if err != nil {
			return nil, err
		}
	}
	d := net.Dialer{Timeout: 15 * time.Second}
	raw, err := d.DialContext(ctx, "tcp", hostPort)
	if err != nil {
		return nil, err
	}
	cfg := &utls.Config{ServerName: serverName, NextProtos: []string{"http/1.1"}}
	pu := utls.UClient(raw, cfg, utls.HelloCustom)
	spec := clientHelloSpec()
	if err := pu.ApplyPreset(&spec); err != nil {
		raw.Close()
		return nil, err
	}
	if err := pu.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	req := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n\r\n"
	if _, err := io.WriteString(pu, req); err != nil {
		pu.Close()
		return nil, err
	}
	br := bufio.NewReader(pu)
	line, err := br.ReadString('\n')
	if err != nil {
		pu.Close()
		return nil, err
	}
	if !strings.Contains(line, " 200") {
		pu.Close()
		return nil, fmt.Errorf("gateway: proxy CONNECT %s: %s", target, strings.TrimSpace(line))
	}
	for {
		l, err := br.ReadString('\n')
		if err != nil || l == "\r\n" {
			break
		}
	}
	return &prefixedConn{Conn: pu, r: br}, nil
}

type prefixedConn struct {
	net.Conn
	r io.Reader
}

func (p *prefixedConn) Read(b []byte) (int, error) { return p.r.Read(b) }
