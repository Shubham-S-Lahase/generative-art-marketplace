package handlers

import (
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestParseBatchPurchaseItems(t *testing.T) {
	firstID := primitive.NewObjectID()
	secondID := primitive.NewObjectID()
	lines, err := parseBatchPurchaseItems([]batchPurchaseRequestItem{
		{ArtworkID: firstID.Hex(), License: " Commercial "},
		{ArtworkID: secondID.Hex(), License: "standard"},
	})
	if err != nil {
		t.Fatalf("parseBatchPurchaseItems() error = %v", err)
	}
	if len(lines) != 2 || lines[0].ArtworkID != firstID || lines[0].License != "commercial" {
		t.Fatalf("parsed checkout lines = %#v", lines)
	}

	tests := []struct {
		name  string
		items []batchPurchaseRequestItem
	}{
		{name: "empty cart"},
		{name: "invalid artwork ID", items: []batchPurchaseRequestItem{{ArtworkID: "bad-id", License: "standard"}}},
		{name: "invalid license", items: []batchPurchaseRequestItem{{ArtworkID: firstID.Hex(), License: "unknown"}}},
		{name: "duplicate artwork", items: []batchPurchaseRequestItem{
			{ArtworkID: firstID.Hex(), License: "standard"},
			{ArtworkID: firstID.Hex(), License: "commercial"},
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseBatchPurchaseItems(test.items); err == nil {
				t.Fatal("parseBatchPurchaseItems() should reject invalid cart")
			}
		})
	}

	tooMany := make([]batchPurchaseRequestItem, maxBatchPurchaseItems+1)
	for i := range tooMany {
		tooMany[i] = batchPurchaseRequestItem{
			ArtworkID: primitive.NewObjectID().Hex(),
			License:   "standard",
		}
	}
	if _, err := parseBatchPurchaseItems(tooMany); err == nil || !strings.Contains(err.Error(), "between 1 and") {
		t.Fatalf("parseBatchPurchaseItems() over-limit error = %v", err)
	}
}
