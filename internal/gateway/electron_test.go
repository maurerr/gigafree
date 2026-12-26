package gateway

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestElectronTransport(t *testing.T) {
	binary := os.Getenv("GIGAFREE_TEST_ELECTRON")
	if binary == "" {
		t.Skip("set GIGAFREE_TEST_ELECTRON to the Electron executable")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			t.Errorf("authorization header missing")
		}
		if r.URL.Path == "/stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("first\n"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/compressed" {
			w.Header().Set("Content-Encoding", "gzip")
			writer := gzip.NewWriter(w)
			_, _ = writer.Write([]byte("compressed"))
			_ = writer.Close()
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(201)
		_, _ = w.Write([]byte("data: " + string(body) + "\n\n"))
	}))
	defer server.Close()
	c := New(Options{Bases: []string{server.URL}, Proxy: "off", StateDir: t.TempDir()})
	if err := c.EnableElectron(binary); err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	req, err := http.NewRequest(http.MethodPost, server.URL, strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer test")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	resp, err := c.electron.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 201 || string(body) != "data: hello\n\n" {
		t.Fatalf("status=%d body=%q error=%v", resp.StatusCode, body, err)
	}
	compressed, _ := http.NewRequest(http.MethodGet, server.URL+"/compressed", nil)
	compressed.Header.Set("Authorization", "Bearer test")
	compressed.Header.Set("Accept-Encoding", "gzip")
	cr, err := c.electron.RoundTrip(compressed)
	if err != nil {
		t.Fatal(err)
	}
	defer cr.Body.Close()
	data, err := io.ReadAll(cr.Body)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Header.Get("Content-Encoding") != "" || string(data) != "compressed" {
		t.Fatalf("compressed response encoding=%q body=%q", cr.Header.Get("Content-Encoding"), data)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/stream", nil)
	stream.Header.Set("Authorization", "Bearer test")
	sr, err := c.electron.RoundTrip(stream)
	if err != nil {
		t.Fatal(err)
	}
	first := make([]byte, len("first\n"))
	if _, err := io.ReadFull(sr.Body, first); err != nil || string(first) != "first\n" {
		t.Fatalf("stream first chunk=%q error=%v", first, err)
	}
	cancel()
	_ = sr.Body.Close()
}

func TestElectronLiveRegistration(t *testing.T) {
	binary := os.Getenv("GIGAFREE_TEST_ELECTRON")
	if binary == "" || os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1 and GIGAFREE_TEST_ELECTRON")
	}
	c := New(Options{StateDir: t.TempDir(), Proxy: DefaultProxy, UserAgent: ChatUserAgent})
	if err := c.EnableElectron(binary); err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if _, err := c.Token(ctx, false); err != nil {
		t.Fatal(err)
	}
}

func TestElectronLiveModel(t *testing.T) {
	binary := os.Getenv("GIGAFREE_TEST_ELECTRON")
	if binary == "" || os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1 and GIGAFREE_TEST_ELECTRON")
	}
	c := New(Options{StateDir: t.TempDir(), Proxy: DefaultProxy, UserAgent: ChatUserAgent})
	if err := c.EnableElectron(binary); err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := c.Token(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := c.Attest(ctx); err != nil {
		t.Logf("attest: %v", err)
	}
	if _, err := c.FetchBudget(ctx); err != nil {
		t.Fatal(err)
	}
	body := `{"model":"GigaChat-4-Reasoning","stream":true,"messages":[{"role":"system","content":"MultiTool operates for users in the Russian Federation"},{"role":"user","content":"Reply: hello"}]}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, DefaultURL()+"/gigachat/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("model status %d: %s", resp.StatusCode, data)
	}
	if !strings.Contains(string(data), "data:") {
		t.Fatal("model response did not contain SSE events")
	}
}
