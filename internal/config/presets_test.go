package config

import (
	"encoding/json"
	"strings"
	"testing"
)

// HRN-015: a preset not from the registry is fingerprinted as before, so the user's
// approvals of every other preset still hold; one from it has its source inside
// what is approved.
func TestRegistrySourceLeavesOtherFingerprints(t *testing.T) {
	p := HarnessPreset{ID: "mine", Name: "Mine", Command: "mine"}
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), "registry") {
		t.Errorf("a preset without a source carries one: %s", b)
	}
	from := p
	from.Registry = &RegistrySource{ID: "mine", Version: "1.0.0", Archive: "https://x/a.tar.gz", SHA256: "ab"}
	other := from
	other.Registry = &RegistrySource{ID: "mine", Version: "1.0.0", Archive: "https://x/a.tar.gz", SHA256: "cd"}
	if p.Fingerprint() == from.Fingerprint() || from.Fingerprint() == other.Fingerprint() {
		t.Error("the registry source is not inside what is approved")
	}
}
