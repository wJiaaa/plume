package sshops

import (
	"strings"
	"testing"
)

func TestStore_RedactHostSecrets(t *testing.T) {
	st, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if _, err := st.Upsert(HostInput{Name: "h1", Address: "10.0.0.1", Port: 22, User: "root", Password: "secret"}); err != nil {
		t.Fatalf("Upsert h1: %v", err)
	}
	if _, err := st.Upsert(HostInput{Name: "h2", Address: "10.0.0.2", Port: 22, User: "ops", Password: "secret-long-pass!"}); err != nil {
		t.Fatalf("Upsert h2: %v", err)
	}
	if _, err := st.Upsert(HostInput{Name: "h3", Address: "10.0.0.3", Port: 22, User: "ops", Password: "RED"}); err != nil {
		t.Fatalf("Upsert h3: %v", err)
	}

	raw := "export PASS=secret-long-pass!\nlogin with secret failed\nkey=RED\nnormal line"
	got := st.RedactHostSecrets(raw)
	if strings.Contains(got, "secret") || strings.Contains(got, "long-pass") || strings.Contains(got, "key=RED") {
		t.Fatalf("expected all host passwords redacted (longest-first), got %q", got)
	}
	if strings.Count(got, "[REDACTED]") != 3 {
		t.Fatalf("expected 3 intact [REDACTED] tokens without self-corruption, got %q", got)
	}
	if !strings.Contains(got, "normal line") {
		t.Fatalf("expected non-secret text preserved, got %q", got)
	}
}
