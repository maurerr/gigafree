package gateway

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
)

// machineHashSalt is the prefix the app hashes with the machine id.
const machineHashSalt = "gigatool-register-v2|"

// MachineID returns the current fake machine ID.
func (c *Client) MachineID() string {
	return c.fakeMachineID()
}

// fakeMachineID returns a generated fake machine id (32 lowercase hex characters).
// It never touches real OS identifiers (/etc/machine-id, Windows registry, ioreg).
// If an override is provided in GIGAFREE_MACHINE_ID or GIGAPROXY_MACHINE_ID, that is used.
// Otherwise, a cryptographically random 32-hex ID is generated and saved to state.
func (c *Client) fakeMachineID() string {
	if id := c.machineIDOverride(); id != "" {
		return id
	}
	if id := c.readState("fake_machine_id"); id != "" {
		return id
	}
	// Also check legacy state name if present
	if id := c.readState("machine_id"); id != "" {
		return id
	}

	return c.generateNewFakeMachineID()
}

func (c *Client) machineIDOverride() string {
	c.mu.Lock()
	override := c.overrideMachineID
	c.mu.Unlock()
	if override != "" {
		return override
	}
	for _, name := range []string{"GIGAFREE_MACHINE_ID", "GIGAPROXY_MACHINE_ID"} {
		if env := strings.TrimSpace(os.Getenv(name)); env != "" {
			return strings.ToLower(env)
		}
	}
	return ""
}

// generateNewFakeMachineID creates a new random 32-hex machine id,
// records it in state, updates the machine hash, and returns it.
func (c *Client) generateNewFakeMachineID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("gateway: entropy failure: " + err.Error())
	}
	id := hex.EncodeToString(b[:])
	c.mu.Lock()
	c.overrideMachineID = id
	c.mu.Unlock()
	c.writeState("fake_machine_id", id)
	c.clearState("machine_id")
	h := hashMachineID(id)
	c.writeState("machine_hash", h)
	return id
}

// validSessionAffinity reports whether s matches the desktop app's session id
// format: "ses_" followed by 28 alphanumeric characters. The vendor gateway's
// deepseek dispatch rejects requests with a missing or malformed session id.
func validSessionAffinity(s string) bool {
	if !strings.HasPrefix(s, "ses_") || len(s) != 32 {
		return false
	}
	for i := 4; i < len(s); i++ {
		b := s[i]
		if !((b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')) {
			return false
		}
	}
	return true
}

// sessionAffinity returns a stable synthetic session id for this install. It
// never reads local application state: the prefix comes from the synthetic
// machine hash and the suffix is random base62, persisted in the state dir.
func (c *Client) sessionAffinity() string {
	if id := c.readState("session_affinity"); validSessionAffinity(id) {
		return id
	}
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	var randBytes [12]byte
	if _, err := rand.Read(randBytes[:]); err != nil {
		panic("gateway: entropy failure: " + err.Error())
	}
	suffix := make([]byte, 12)
	for i, b := range randBytes {
		suffix[i] = alphabet[int(b)%len(alphabet)]
	}
	h := c.machineHash()
	prefix := h
	if len(prefix) < 16 {
		prefix = hex.EncodeToString(sha256.New().Sum(nil))
	}
	id := "ses_" + prefix[:16] + string(suffix)
	c.writeState("session_affinity", id)
	return id
}

// machineHash returns the stable registration machine hash:
// sha256("gigatool-register-v2|" + fakeMachineID).
func (c *Client) machineHash() string {
	if id := c.machineIDOverride(); id != "" {
		h := hashMachineID(id)
		if h != "" {
			c.writeState("machine_hash", h)
		}
		return h
	}
	if h := c.readState("machine_hash"); h != "" {
		return h
	}
	fakeID := c.fakeMachineID()
	h := hashMachineID(fakeID)
	if h == "" {
		h = randomHash()
	}
	c.writeState("machine_hash", h)
	return h
}

func hashMachineID(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(machineHashSalt + raw))
	return hex.EncodeToString(sum[:])
}
