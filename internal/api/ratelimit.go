package api

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// rateLimiter is a fixed-window per-client-IP limiter. It exists so a leaked
// API key (or key guessing) cannot hammer the upstream gateway quota
// unbounded; it is not a substitute for real access control.
type rateLimiter struct {
	limit  int           // max requests per window; <=0 disables
	window time.Duration // window length
	now    func() time.Time

	mu      sync.Mutex
	clients map[string]*rateWindow
}

type rateWindow struct {
	start time.Time
	count int
}

func newRateLimiter(perMinute int) *rateLimiter {
	return &rateLimiter{
		limit:   perMinute,
		window:  time.Minute,
		now:     time.Now,
		clients: make(map[string]*rateWindow),
	}
}

// allow reports whether a request from ip may proceed, and if not, how long
// until the current window resets.
func (rl *rateLimiter) allow(ip string) (bool, time.Duration) {
	if rl.limit <= 0 {
		return true, 0
	}
	now := rl.now()
	rl.mu.Lock()
	defer rl.mu.Unlock()
	// Opportunistic cleanup so the map cannot grow without bound.
	if len(rl.clients) > 4096 {
		for k, w := range rl.clients {
			if now.Sub(w.start) >= rl.window {
				delete(rl.clients, k)
			}
		}
	}
	w, ok := rl.clients[ip]
	if !ok || now.Sub(w.start) >= rl.window {
		rl.clients[ip] = &rateWindow{start: now, count: 1}
		return true, 0
	}
	if w.count >= rl.limit {
		return false, rl.window - now.Sub(w.start)
	}
	w.count++
	return true, 0
}

func (rl *rateLimiter) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Fly health checks hit /health frequently; never throttle them.
		if r.URL.Path == "/health" {
			next.ServeHTTP(w, r)
			return
		}
		if ok, retry := rl.allow(clientIP(r)); !ok {
			secs := int(retry.Seconds()) + 1
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			writeError(w, http.StatusTooManyRequests, "rate_limit_error",
				"rate limit exceeded, retry after "+strconv.Itoa(secs)+"s", "rate_limit")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP identifies the caller. Fly-Client-IP / X-Forwarded-For are set by
// the Fly proxy in the deployed setup; when the binary is exposed directly
// those headers are client-controlled, so treat this as abuse damping, not
// authentication.
func clientIP(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("Fly-Client-IP")); ip != "" {
		return ip
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if first, _, found := strings.Cut(xff, ","); found {
			return strings.TrimSpace(first)
		}
		return strings.TrimSpace(xff)
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}
