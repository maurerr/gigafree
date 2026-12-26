package api

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"gigafree/internal/config"
	"gigafree/internal/gateway"
	"gigafree/internal/gigachat"
)

// TestLiveDeepseekAdmission checks that the OpenAI proxy path admits
// deepseek-v4.1-flash through the vendor gateway. Run with LIVE=1.
func TestLiveDeepseekAdmission(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	gw := gateway.New(gateway.Options{
		StateDir:  t.TempDir(),
		UserAgent: gateway.ChatUserAgent,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := gw.Token(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := gw.Attest(ctx); err != nil {
		t.Logf("attest: %v", err)
	}
	if _, err := gw.FetchBudget(ctx); err != nil {
		t.Fatalf("budget: %v", err)
	}

	client, err := gigachat.New(gigachat.Options{
		BaseURL:   gateway.DefaultURL() + "/gigachat",
		UserAgent: gateway.ChatUserAgent,
	})
	if err != nil {
		t.Fatal(err)
	}
	client.SetGateway(gw.HTTP(), gw.Token)

	cfg := &config.Config{
		Addr:         ":0",
		BaseURL:      gateway.DefaultURL() + "/gigachat",
		DefaultModel: "gigachat-4",
		APIKeys:      []string{"test"},
		MaxBodyBytes: 1 << 20,
		Mode:         "gateway",
	}
	srv := New(cfg, client, log.New(io.Discard, "", 0))
	srv.EnableGateway(gw)

	for _, stream := range []bool{false, true} {
		body := `{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"ping"}],"stream":` +
			map[bool]string{true: "true", false: "false"}[stream] + `}`
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test")
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("deepseek stream=%v status = %d: %s", stream, rec.Code, rec.Body.String())
		}
		if stream && !strings.Contains(rec.Body.String(), "chat.completion.chunk") {
			t.Fatalf("expected SSE chunks, got: %s", rec.Body.String())
		}
	}
}
