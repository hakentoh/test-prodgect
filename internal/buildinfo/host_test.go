package buildinfo

import (
	"encoding/json"
	"testing"
)

func TestHostContract(t *testing.T) {
	var source struct {
		Schema    int
		Component string
	}
	if err := json.Unmarshal([]byte(hostJSON), &source); err != nil || source.Schema != 1 || source.Component != "rf4ss" {
		t.Fatalf("invalid host contract header: %+v, %v", source, err)
	}
	h := Host()
	if h.HostAPI != "1" || h.GameVersion != "4.0.25034" || len(h.Capabilities) == 0 {
		t.Fatalf("invalid contract: %+v", h)
	}
	seen := make(map[string]bool)
	for _, name := range h.Capabilities {
		if name == "" || seen[name] {
			t.Fatalf("invalid or duplicate capability %q", name)
		}
		seen[name] = true
	}
	h.Capabilities[0] = "mutated"
	if Host().Capabilities[0] == "mutated" {
		t.Fatal("callers share mutable capabilities")
	}
}
