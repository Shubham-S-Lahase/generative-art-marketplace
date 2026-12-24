package handlers

import (
	"strings"
	"testing"
)

func TestNormalizePresetName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "trims whitespace", input: "  Sunset Spiral  ", want: "Sunset Spiral"},
		{name: "rejects empty names", input: "   ", wantErr: true},
		{name: "accepts sixty characters", input: strings.Repeat("界", 60), want: strings.Repeat("界", 60)},
		{name: "rejects names over sixty characters", input: strings.Repeat("界", 61), wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := normalizePresetName(test.input)
			if (err != nil) != test.wantErr {
				t.Fatalf("normalizePresetName() error = %v, wantErr %t", err, test.wantErr)
			}
			if got != test.want {
				t.Errorf("normalizePresetName() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestValidatePresetParameters(t *testing.T) {
	if err := validatePresetParameters(nil); err == nil {
		t.Fatal("validatePresetParameters(nil) should reject missing parameters")
	}
	if err := validatePresetParameters(map[string]any{}); err == nil {
		t.Fatal("validatePresetParameters(empty map) should reject empty parameters")
	}
	if err := validatePresetParameters(map[string]any{"pattern": "spiral"}); err != nil {
		t.Fatalf("validatePresetParameters(valid map) error = %v", err)
	}
}
