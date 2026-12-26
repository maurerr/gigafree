package gateway

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

//go:embed electron_sidecar.js
var electronScript []byte

type electronTransport struct {
	client *http.Client
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	dir    string
	done   chan error
	once   sync.Once
}

// EnableElectron switches the gateway's network I/O to an Electron sidecar.
// It must be called before the client is used concurrently.
func (c *Client) EnableElectron(binary string) error {
	if runtime.GOOS != "linux" {
		return errors.New("Electron transport currently supports Linux only")
	}
	if c.electron != nil {
		return errors.New("Electron transport already enabled")
	}
	if binary == "" {
		binary = "tools/electron/node_modules/.bin/electron"
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "gigafree-electron-")
	if err != nil {
		return err
	}
	socket := filepath.Join(dir, "http.sock")
	script := filepath.Join(dir, "sidecar.js")
	if err = os.WriteFile(script, electronScript, 0600); err != nil {
		os.RemoveAll(dir)
		return err
	}
	cmd := exec.Command(binary, script)
	cmd.Env = append(os.Environ(), "GIGAFREE_SIDECAR_SOCKET="+socket, "GIGAFREE_SIDECAR_PROXY="+c.proxyAddr())
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		os.RemoveAll(dir)
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		os.RemoveAll(dir)
		return err
	}
	if err = cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return fmt.Errorf("start Electron (run make install-electron): %w", err)
	}
	t := &electronTransport{cmd: cmd, stdin: stdin, dir: dir, done: make(chan error, 1)}
	go func() { t.done <- cmd.Wait() }()
	ready := make(chan bool, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if scanner.Text() == "READY" {
				ready <- true
				return
			}
		}
		ready <- false
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Close()
			return errors.New("Electron exited before becoming ready")
		}
	case <-time.After(30 * time.Second):
		t.Close()
		return errors.New("Electron startup timed out")
	}
	local := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
		DisableCompression: true,
	}
	t.client = &http.Client{Transport: local}
	c.electron = t
	c.http.Transport.(*transport).override = t
	c.reg.Transport = t
	return nil
}

func (t *electronTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	meta, err := json.Marshal(struct {
		URL     string      `json:"url"`
		Method  string      `json:"method"`
		Headers http.Header `json:"headers"`
	}{req.URL.String(), req.Method, req.Header})
	if err != nil {
		return nil, err
	}
	local, err := http.NewRequestWithContext(req.Context(), http.MethodPost, "http://sidecar/", req.Body)
	if err != nil {
		return nil, err
	}
	local.Header.Set("X-Gigafree-Metadata", base64.StdEncoding.EncodeToString(meta))
	resp, err := t.client.Transport.RoundTrip(local)
	if resp != nil {
		resp.Request = req
	}
	return resp, err
}

func (t *electronTransport) Close() error {
	t.once.Do(func() {
		_ = t.stdin.Close()
		select {
		case <-t.done:
		case <-time.After(3 * time.Second):
			_ = t.cmd.Process.Kill()
			<-t.done
		}
		_ = os.RemoveAll(t.dir)
	})
	return nil
}

// Close stops the optional Electron sidecar.
func (c *Client) Close() error {
	if c.electron != nil {
		return c.electron.Close()
	}
	return nil
}
