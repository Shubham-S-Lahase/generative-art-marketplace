package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestUserJSONKeepsVerificationApplicationPrivate(t *testing.T) {
	data, err := json.Marshal(User{
		Username:               "creator",
		IsVerified:             true,
		VerificationStatus:     "pending",
		VerificationStatement:  "Private verification application",
		VerificationReviewNote: "Internal reviewer note",
	})
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}

	body := string(data)
	if !strings.Contains(body, `"isVerified":true`) {
		t.Fatalf("verified badge state missing from JSON: %s", body)
	}
	for _, privateField := range []string{"verificationStatus", "verificationStatement", "verificationReviewNote"} {
		if strings.Contains(body, privateField) {
			t.Errorf("private field %q was included in user JSON: %s", privateField, body)
		}
	}
}
