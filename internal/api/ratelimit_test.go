package api

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gigafree/internal/config"
)

func TestRateLimiterBlocksAfterLimitAndResets(t *testing.T) {
	rl := newRateLimiter(3)
	now := time.Unix(1_700_000_000, 0)
	rl.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if ok, _ := rl.allow("1.2.3.4"); !ok {
			t.Fatalf("request %d blocked early", i+1)
		}
	}
	ok, retry := rl.allow("1.2.3.4")
	if ok || retry <= 0 || retry > time.Minute {
		t.Fatalf("4th request: ok=%v retry=%v", ok, retry)
	}
	if ok, _ := rl.allow("5.6.7.8"); !ok {
		t.Fatal("different IP must have its own window")
	}
	now = now.Add(61 * time.Second)
	if ok, _ := rl.allow("1.2.3.4"); !ok {
		t.Fatal("window must reset after a minute")
	}
}

func TestRateLimitMiddlewareAndHealthExempt(t *testing.T) {
	cfg := &config.Config{APIKeys: []string{"k"}, RateLimitPerMinute: 2}
	h := New(cfg, nil, log.New(io.Discard, "", 0)).Handler()
	do := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Fly-Client-IP", "9.9.9.9")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	// Unauthenticated requests still count, so key guessing is throttled.
	if rec := do("/v1/models"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("1st: %d", rec.Code)
	}
	if rec := do("/v1/models"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("2nd: %d", rec.Code)
	}
	rec := do("/v1/models")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("3rd: %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
	if !strings.Contains(rec.Body.String(), "rate_limit") {
		t.Fatalf("body = %s", rec.Body.String())
	}
	for i := 0; i < 5; i++ {
		if rec := do("/health"); rec.Code == http.StatusTooManyRequests {
			t.Fatal("/health must be exempt")
		}
	}
}
