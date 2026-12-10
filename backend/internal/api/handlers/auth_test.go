package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestHashResetToken(t *testing.T) {
	token := "a-reset-token"
	got := hashResetToken(token)

	expectedHash := sha256.Sum256([]byte(token))
	expected := hex.EncodeToString(expectedHash[:])
	if got != expected {
		t.Fatalf("hashResetToken() = %q, want %q", got, expected)
	}
	if got == token {
		t.Fatal("reset token must not be stored in plaintext")
	}
}
