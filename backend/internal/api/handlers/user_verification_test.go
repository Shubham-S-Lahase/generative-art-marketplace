package handlers

import (
	"strings"
	"testing"
)

func TestValidateVerificationStatement(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "valid", value: strings.Repeat("a", 30)},
		{name: "too short", value: strings.Repeat("a", 29), wantErr: true},
		{name: "too long", value: strings.Repeat("a", maxVerificationStatementLength+1), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateVerificationStatement(tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateVerificationStatement() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateVerificationDecision(t *testing.T) {
	tests := []struct {
		name       string
		status     string
		reviewNote string
		wantErr    bool
	}{
		{name: "approve", status: "approved"},
		{name: "reject with note", status: "rejected", reviewNote: "Please add more public portfolio details."},
		{name: "unsupported status", status: "pending", wantErr: true},
		{name: "oversized note", status: "approved", reviewNote: strings.Repeat("a", maxVerificationReviewNoteLength+1), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateVerificationDecision(tt.status, tt.reviewNote)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateVerificationDecision() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
