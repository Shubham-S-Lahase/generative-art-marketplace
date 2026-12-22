package handlers

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"

	"generative-art-marketplace/internal/models"
)

func TestApplyMatureContentFilterHidesMatureByDefault(t *testing.T) {
	filter := bson.M{"isPublic": true}
	applyMatureContentFilter(filter, false)

	matureFilter, ok := filter["isMature"].(bson.M)
	if !ok || matureFilter["$ne"] != true {
		t.Fatalf("default mature filter = %#v, want isMature != true", filter["isMature"])
	}
}

func TestIncludeMatureContentRequiresExplicitOptIn(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, testCase := range []struct {
		query string
		want  bool
	}{
		{query: "", want: false},
		{query: "?includeMature=false", want: false},
		{query: "?includeMature=true", want: true},
	} {
		context, _ := gin.CreateTestContext(httptest.NewRecorder())
		context.Request = httptest.NewRequest("GET", "/artworks"+testCase.query, nil)
		if got := includeMatureContent(context); got != testCase.want {
			t.Errorf("includeMatureContent(%q) = %t, want %t", testCase.query, got, testCase.want)
		}
	}
}

func TestViewerCanAccessMatureArtwork(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ownerID := primitive.NewObjectID()
	artwork := models.Artwork{UserID: ownerID, IsMature: true}

	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest("GET", "/artwork", nil)
	if viewerCanAccessMatureArtwork(context, artwork) {
		t.Fatal("mature artwork should be hidden from anonymous viewers by default")
	}

	context.Set("userID", ownerID)
	if !viewerCanAccessMatureArtwork(context, artwork) {
		t.Fatal("owner should be able to access their mature artwork")
	}

	optedIn, _ := gin.CreateTestContext(httptest.NewRecorder())
	optedIn.Request = httptest.NewRequest("GET", "/artwork?includeMature=true", nil)
	if !viewerCanAccessMatureArtwork(optedIn, artwork) {
		t.Fatal("viewer who explicitly opted in should be able to access mature artwork")
	}
}

func TestParseBulkArtworkIDs(t *testing.T) {
	firstID := primitive.NewObjectID()
	secondID := primitive.NewObjectID()

	parsed, err := parseBulkArtworkIDs([]string{firstID.Hex(), secondID.Hex()})
	if err != nil {
		t.Fatalf("parseBulkArtworkIDs() error = %v", err)
	}
	if len(parsed) != 2 || parsed[0] != firstID || parsed[1] != secondID {
		t.Fatalf("parseBulkArtworkIDs() = %v, want the two IDs in input order", parsed)
	}

	invalidInputs := [][]string{
		nil,
		[]string{"not-an-object-id"},
		[]string{firstID.Hex(), firstID.Hex()},
		make([]string, maxBulkArtworkCount+1),
	}
	for _, ids := range invalidInputs {
		if _, err := parseBulkArtworkIDs(ids); err == nil {
			t.Errorf("parseBulkArtworkIDs(%v) expected an error", ids)
		}
	}
}

func TestValidateBulkArtworkAction(t *testing.T) {
	for _, testCase := range []struct {
		action string
		tag    string
		valid  bool
	}{
		{action: "publish", valid: true},
		{action: "delete", valid: true},
		{action: "add_tag", tag: "featured", valid: true},
		{action: "remove_tag", tag: "featured", valid: true},
		{action: "add_tag", valid: false},
		{action: "unknown", valid: false},
		{action: "publish", tag: "unexpected", valid: false},
	} {
		err := validateBulkArtworkAction(testCase.action, testCase.tag)
		if (err == nil) != testCase.valid {
			t.Errorf("validateBulkArtworkAction(%q, %q) error = %v, valid %t", testCase.action, testCase.tag, err, testCase.valid)
		}
	}
}
