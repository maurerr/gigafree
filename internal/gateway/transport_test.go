package gateway

import (
	"net/http"
	"testing"
)

// The gateway transport is HTTP/1.1-only (the uTLS dial offers just
// http/1.1). When Go dials TLS itself -- ProxyFromEnvironment set, so
// DialTLSContext is bypassed -- ALPN must not offer h2, or a gateway that
// selects h2 speaks HTTP/2 to the HTTP/1.x parser.
func TestGatewayTransportPinsHTTP1ALPN(t *testing.T) {
	c := New(Options{StateDir: t.TempDir()})
	tr, ok := c.http.Transport.(*transport)
	if !ok {
		t.Fatalf("transport type = %T", c.http.Transport)
	}
	base := tr.base
	if base.ForceAttemptHTTP2 {
		t.Fatal("ForceAttemptHTTP2 = true, want false")
	}
	if _, ok := base.TLSNextProto["h2"]; ok {
		t.Fatal("TLSNextProto has an h2 handler, want HTTP/1.1 only")
	}
	if base.TLSClientConfig == nil {
		t.Fatal("TLSClientConfig = nil: Go would offer h2 in ALPN despite HTTP/2 being disabled")
	}
	if got := base.TLSClientConfig.NextProtos; len(got) != 1 || got[0] != "http/1.1" {
		t.Fatalf("NextProtos = %v, want [http/1.1]", got)
	}
	var _ http.RoundTripper = tr
}
