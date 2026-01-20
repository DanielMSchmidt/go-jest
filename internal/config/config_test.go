package config

import "testing"

func TestMatchesAny(t *testing.T) {
	patterns := []string{"internal/**", "cmd/*"}
	if !MatchesAny(patterns, "internal/foo/bar") {
		t.Fatalf("expected match for internal/**")
	}
	if MatchesAny(patterns, "pkg/foo") {
		t.Fatalf("did not expect match for pkg/foo")
	}
	if !MatchesAny(patterns, "cmd/main") {
		t.Fatalf("expected match for cmd/*")
	}
}
