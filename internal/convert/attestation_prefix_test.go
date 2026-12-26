package convert

import (
	"encoding/json"
	"strings"
	"testing"

	"gigafree/internal/openai"
)

func TestClientAttestationIsAuthenticPrefix(t *testing.T) {
	req := &openai.ChatRequest{
		Model:    "gigachat-4",
		Messages: []openai.Message{{Role: "user", Content: json.RawMessage(`"hi"`)}},
	}
	out, err := Translate(req, Options{DefaultModel: "GigaChat-4-Reasoning", ClientAttestation: true})
	if err != nil {
		t.Fatal(err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	s, _ := msgs[0]["content"].(string)
	if !strings.HasPrefix(s, ClientAttestation) {
		t.Fatalf("attestation is not the authentic client prompt prefix: %q", s)
	}
	if !strings.Contains(s, "help users research") {
		t.Fatalf("attestation lacks second client prompt line: %q", s)
	}
}
