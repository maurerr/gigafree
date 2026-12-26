package api

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"runtime/debug"
	"strings"

	"log"

	"gigafree/internal/openai"
)

// readSSE parses a text/event-stream body and invokes fn for every data line.
// Comment lines and event names are ignored; [DONE] ends the loop.
func readSSE(r io.Reader, fn func(payload []byte) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	var data []string
	flush := func() error {
		if len(data) == 0 {
			return nil
		}
		joined := strings.Join(data, "\n")
		data = data[:0]
		if strings.TrimSpace(joined) == "[DONE]" {
			return errDone
		}
		return fn([]byte(joined))
	}
	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		if line == "" {
			if err := flush(); err != nil {
				if err == errDone {
					return nil
				}
				return err
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
		// Other SSE fields (event:, id:, retry:) carry nothing we relay.
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if err := flush(); err != nil && err != errDone {
		return err
	}
	return nil
}

var errDone = &doneError{}

type doneError struct{}

func (*doneError) Error() string { return "stream done" }

func writeSSE(w io.Writer, v interface{}) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(w, "data: "); err != nil {
		return err
	}
	if _, err := w.Write(b); err != nil {
		return err
	}
	_, err = io.WriteString(w, "\n\n")
	return err
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":{"message":"encode failure","type":"server_error"}}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func writeError(w http.ResponseWriter, status int, typ, message, code string) {
	writeJSON(w, status, openai.NewError(message, typ, code))
}

func withRecovery(logger *log.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.Printf("panic serving %s %s: %v\n%s", r.Method, r.URL.Path, rec, debug.Stack())
				writeError(w, http.StatusInternalServerError, "server_error", "internal error", "panic")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
