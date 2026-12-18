package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGenerateSessionSummaryUsesConfiguredClaudeBinary pins that the
// summarizer runs config's claudeBinary, so a server whose PATH lacks claude
// still titles sessions.
func TestGenerateSessionSummaryUsesConfiguredClaudeBinary(t *testing.T) {
	t.Setenv("AGENC_CLAUDE_BIN", "")
	t.Setenv("PATH", "")
	configured := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(configured, []byte("#!/bin/sh\necho Fixing the login bug\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := generateSessionSummary(context.Background(), t.TempDir(), configured, "please fix login", 10)
	if err != nil {
		t.Fatalf("generateSessionSummary: %v", err)
	}
	if got != "Fixing the login bug" {
		t.Errorf("summary = %q, want %q", got, "Fixing the login bug")
	}
}

// TestGenerateSessionSummaryReportsABadConfiguredClaudeBinary pins that a
// claudeBinary pointing nowhere is named in the error.
func TestGenerateSessionSummaryReportsABadConfiguredClaudeBinary(t *testing.T) {
	t.Setenv("AGENC_CLAUDE_BIN", "")
	missing := filepath.Join(t.TempDir(), "nope", "claude")

	_, err := generateSessionSummary(context.Background(), t.TempDir(), missing, "please fix login", 10)
	if err == nil {
		t.Fatal("generateSessionSummary succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "claudeBinary") {
		t.Errorf("error does not name claudeBinary: %v", err)
	}
}
