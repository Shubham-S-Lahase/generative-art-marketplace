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
