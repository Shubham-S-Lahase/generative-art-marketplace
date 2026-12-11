package handlers

import "testing"

func TestValidateReviewRequest(t *testing.T) {
	tests := []struct {
		name       string
		targetType string
		status     string
		action     string
		note       string
		wantErr    bool
	}{
		{name: "resolve artwork without action", targetType: "artwork", status: "resolved", action: "none"},
		{name: "hide artwork", targetType: "artwork", status: "resolved", action: "hide_artwork"},
		{name: "delete comment", targetType: "comment", status: "resolved", action: "delete_comment"},
		{name: "dismiss user report", targetType: "user", status: "dismissed", action: "none"},
		{name: "cannot hide user", targetType: "user", status: "resolved", action: "hide_artwork", wantErr: true},
		{name: "cannot take action when dismissed", targetType: "artwork", status: "dismissed", action: "hide_artwork", wantErr: true},
		{name: "reject unsupported status", targetType: "artwork", status: "pending", action: "none", wantErr: true},
		{name: "reject oversized note", targetType: "user", status: "resolved", action: "none", note: string(make([]byte, maxReviewNoteLength+1)), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateReviewRequest(tt.targetType, tt.status, tt.action, tt.note)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateReviewRequest() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
