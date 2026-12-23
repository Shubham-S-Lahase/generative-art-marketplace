package handlers

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"reflect"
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

func TestArtworkVersionFromPreservesEditableState(t *testing.T) {
	artworkID := primitive.NewObjectID()
	userID := primitive.NewObjectID()
	artwork := models.Artwork{
		ID:          artworkID,
		UserID:      userID,
		Title:       "Before",
		Description: "Previous description",
		Parameters:  map[string]any{"seed": float64(42)},
		Tags:        []string{"abstract"},
		ImageURL:    "https://example.com/before.png",
		PreviewURL:  "https://example.com/before-preview.png",
		IsPublic:    true,
		IsMature:    true,
		Category:    "digital",
		Marketplace: models.MarketplaceInfo{ForSale: true, Price: 25},
	}

	version := artworkVersionFrom(artwork, 3)
	if version.ArtworkID != artworkID || version.UserID != userID || version.Version != 3 {
		t.Fatalf("unexpected version identity: %#v", version)
	}
	if version.Title != artwork.Title || version.Description != artwork.Description {
		t.Fatalf("editable text was not preserved: %#v", version)
	}
	if version.ImageURL != artwork.ImageURL || version.PreviewURL != artwork.PreviewURL {
		t.Fatalf("image references were not preserved: %#v", version)
	}
	if !reflect.DeepEqual(version.Parameters, artwork.Parameters) ||
		!reflect.DeepEqual(version.Tags, artwork.Tags) ||
		!reflect.DeepEqual(version.Marketplace, artwork.Marketplace) {
		t.Fatalf("artwork settings were not preserved: %#v", version)
	}
}

func TestArtworkDuplicateHashIsStable(t *testing.T) {
	first := map[string]any{"seed": float64(42), "pattern": "circles", "colors": []any{"#fff", "#000"}}
	second := map[string]any{"colors": []any{"#fff", "#000"}, "pattern": "circles", "seed": float64(42)}

	firstHash, err := artworkDuplicateHash(first)
	if err != nil {
		t.Fatalf("artworkDuplicateHash(first) error = %v", err)
	}
	secondHash, err := artworkDuplicateHash(second)
	if err != nil {
		t.Fatalf("artworkDuplicateHash(second) error = %v", err)
	}
	if firstHash != secondHash {
		t.Fatalf("canonical parameter maps produced different hashes: %q != %q", firstHash, secondHash)
	}
}

func TestDuplicateParameterSimilarity(t *testing.T) {
	source := map[string]any{"pattern": "circles", "seed": float64(42), "complexity": float64(5)}
	exactParameters := map[string]any{"pattern": "circles", "seed": float64(42), "complexity": float64(5)}
	similarParameters := map[string]any{"pattern": "circles", "seed": float64(99), "complexity": float64(5)}
	differentParameters := map[string]any{"pattern": "lines", "seed": float64(42), "complexity": float64(5)}

	if score := duplicateParameterSimilarity(source, exactParameters); score != 100 {
		t.Fatalf("exact parameter score = %d, want 100", score)
	}
	if score := duplicateParameterSimilarity(source, similarParameters); score != 90 {
		t.Fatalf("similar parameter score = %d, want 90", score)
	}
	if score := duplicateParameterSimilarity(source, differentParameters); score != 0 {
		t.Fatalf("different parameter score = %d, want 0", score)
	}
}

func TestSafeExportFilename(t *testing.T) {
	tests := []struct {
		title string
		want  string
	}{
		{title: "  Sunset / Dreams!  ", want: "sunset-dreams"},
		{title: "---", want: ""},
		{title: "Nice Artwork 2026", want: "nice-artwork-2026"},
	}
	for _, testCase := range tests {
		if got := safeExportFilename(testCase.title); got != testCase.want {
			t.Errorf("safeExportFilename(%q) = %q, want %q", testCase.title, got, testCase.want)
		}
	}
}

func TestExportImageExtension(t *testing.T) {
	if got := exportImageExtension("image/png", "https://example.com/file"); got != ".png" {
		t.Errorf("PNG extension = %q, want .png", got)
	}
	if got := exportImageExtension("", "https://example.com/file.webp"); got != ".webp" {
		t.Errorf("URL extension = %q, want .webp", got)
	}
	if got := exportImageExtension("application/octet-stream", "https://example.com/file"); got != ".img" {
		t.Errorf("fallback extension = %q, want .img", got)
	}
}

func TestAddRasterWatermarkProducesPNG(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			source.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	var sourceBytes bytes.Buffer
	if err := png.Encode(&sourceBytes, source); err != nil {
		t.Fatalf("png.Encode() error = %v", err)
	}

	watermarked, err := addRasterWatermark(sourceBytes.Bytes(), "Shubh's Art", 35, "bottom-right")
	if err != nil {
		t.Fatalf("addRasterWatermark() error = %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(watermarked))
	if err != nil {
		t.Fatalf("watermarked output is not PNG: %v", err)
	}
	if decoded.Bounds().Dx() != 320 || decoded.Bounds().Dy() != 240 {
		t.Fatalf("watermarked dimensions = %dx%d, want 320x240", decoded.Bounds().Dx(), decoded.Bounds().Dy())
	}
	changedPixels := 0
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			got := color.NRGBAModel.Convert(decoded.At(x, y)).(color.NRGBA)
			if got.A != 255 {
				t.Fatalf("watermark made artwork pixel (%d,%d) transparent", x, y)
			}
			if got != source.NRGBAAt(x, y) {
				changedPixels++
			}
		}
	}
	if changedPixels == 0 {
		t.Fatal("watermark text did not change any artwork pixels")
	}
	for _, char := range []rune{'H', '\''} {
		litPixels := 0
		for _, row := range watermarkGlyphs[char] {
			for _, pixel := range row {
				if pixel == '1' {
					litPixels++
				}
			}
		}
		if litPixels == 0 {
			t.Errorf("watermark glyph %q is blank", char)
		}
	}
}
