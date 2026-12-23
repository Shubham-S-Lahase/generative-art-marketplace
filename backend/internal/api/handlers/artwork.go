package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"generative-art-marketplace/internal/config"
	"generative-art-marketplace/internal/models"
	"generative-art-marketplace/pkg/cloudinary"
	"generative-art-marketplace/pkg/colorsearch"
	"generative-art-marketplace/pkg/database"
	"generative-art-marketplace/pkg/generator"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"golang.org/x/image/webp"
)

type ArtworkHandler struct {
	db         *database.MongoDB
	cfg        *config.Config
	cloudinary *cloudinary.Service
}

var mentionPattern = regexp.MustCompile(`(?i)(?:^|[^a-z0-9_])@([a-z0-9_]{3,30})`)

func NewArtworkHandler(db *database.MongoDB, cfg *config.Config, cloudinaryService *cloudinary.Service) *ArtworkHandler {
	return &ArtworkHandler{db: db, cfg: cfg, cloudinary: cloudinaryService}
}

// ArtworkWithUser extends Artwork with username and viewer-specific fields.
type ArtworkWithUser struct {
	models.Artwork
	Username     string `json:"username"`
	Bookmarked   bool   `json:"bookmarked,omitempty"`
	RemixOfTitle string `json:"remixOfTitle,omitempty"`
}

// populateUsernames adds username to artworks by looking up users.
func (h *ArtworkHandler) populateUsernames(artworks []models.Artwork) []ArtworkWithUser {
	result := make([]ArtworkWithUser, len(artworks))
	for i, artwork := range artworks {
		result[i] = ArtworkWithUser{Artwork: artwork}
		var user models.User
		if err := h.db.Users().FindOne(context.TODO(), bson.M{"_id": artwork.UserID}).Decode(&user); err == nil {
			result[i].Username = user.Username
		}
	}
	return result
}

func (h *ArtworkHandler) bookmarkSetForViewer(c *gin.Context) map[primitive.ObjectID]bool {
	set := make(map[primitive.ObjectID]bool)
	viewerID, ok := c.Get("userID")
	if !ok {
		return set
	}
	cursor, err := h.db.Bookmarks().Find(context.TODO(), bson.M{"userId": viewerID.(primitive.ObjectID)})
	if err != nil {
		return set
	}
	defer cursor.Close(context.TODO())
	for cursor.Next(context.TODO()) {
		var b models.Bookmark
		if cursor.Decode(&b) == nil {
			set[b.ArtworkID] = true
		}
	}
	return set
}

func (h *ArtworkHandler) enrichForViewer(c *gin.Context, items []ArtworkWithUser) []ArtworkWithUser {
	if len(items) == 0 {
		return items
	}
	bookmarks := h.bookmarkSetForViewer(c)
	remixIDs := make([]primitive.ObjectID, 0)
	for _, item := range items {
		if item.RemixOfID != nil {
			remixIDs = append(remixIDs, *item.RemixOfID)
		}
	}
	titleByID := h.artworkTitlesByIDs(remixIDs)
	for i := range items {
		if bookmarks[items[i].ID] {
			items[i].Bookmarked = true
		}
		if items[i].RemixOfID != nil {
			if title, ok := titleByID[*items[i].RemixOfID]; ok {
				items[i].RemixOfTitle = title
			}
		}
	}
	return items
}

func (h *ArtworkHandler) artworkTitlesByIDs(ids []primitive.ObjectID) map[primitive.ObjectID]string {
	out := make(map[primitive.ObjectID]string)
	if len(ids) == 0 {
		return out
	}
	cursor, err := h.db.Artworks().Find(context.TODO(), bson.M{"_id": bson.M{"$in": ids}},
		options.Find().SetProjection(bson.M{"title": 1}))
	if err != nil {
		return out
	}
	defer cursor.Close(context.TODO())
	for cursor.Next(context.TODO()) {
		var a models.Artwork
		if cursor.Decode(&a) == nil {
			out[a.ID] = a.Title
		}
	}
	return out
}

func (h *ArtworkHandler) maybeMarkVerified(artwork *models.Artwork) {
	if artwork.IsVerified {
		return
	}
	if artwork.Metrics.Likes >= 5 || artwork.IsFeatured || artwork.Metrics.Views >= 100 {
		_, _ = h.db.Artworks().UpdateOne(context.TODO(), bson.M{"_id": artwork.ID}, bson.M{"$set": bson.M{"isVerified": true}})
		artwork.IsVerified = true
	}
}

func includeMatureContent(c *gin.Context) bool {
	return c.Query("includeMature") == "true"
}

func applyMatureContentFilter(filter bson.M, includeMature bool) {
	if !includeMature {
		filter["isMature"] = bson.M{"$ne": true}
	}
}

func viewerCanAccessMatureArtwork(c *gin.Context, artwork models.Artwork) bool {
	if !artwork.IsMature || includeMatureContent(c) {
		return true
	}
	viewerID, exists := c.Get("userID")
	if !exists {
		return false
	}
	userObjectID, ok := viewerID.(primitive.ObjectID)
	return ok && userObjectID == artwork.UserID
}

func (h *ArtworkHandler) GetArtworks(c *gin.Context) {
	// Parse query parameters
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	category := c.Query("category")
	sortBy := c.DefaultQuery("sort", "recent")
	user := c.Query("userId")
	priceMin, _ := strconv.ParseFloat(c.DefaultQuery("priceMin", "0"), 64)
	priceMax, _ := strconv.ParseFloat(c.DefaultQuery("priceMax", "0"), 64)
	forSale := c.Query("forSale")
	license := c.Query("license")
	q := strings.TrimSpace(c.Query("q"))
	tags := strings.TrimSpace(c.Query("tags"))
	dateFrom := c.Query("dateFrom")
	dateTo := c.Query("dateTo")
	idsParam := strings.TrimSpace(c.Query("ids"))

	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	// Build filter
	filter := bson.M{"isPublic": true}
	applyMatureContentFilter(filter, includeMatureContent(c))
	if idsParam != "" {
		idParts := strings.Split(idsParam, ",")
		oids := make([]primitive.ObjectID, 0, len(idParts))
		for _, part := range idParts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if oid, err := primitive.ObjectIDFromHex(part); err == nil {
				oids = append(oids, oid)
			}
		}
		if len(oids) > 0 {
			filter["_id"] = bson.M{"$in": oids}
		}
	}
	if q != "" {
		filter["$or"] = []bson.M{
			{"title": bson.M{"$regex": q, "$options": "i"}},
			{"description": bson.M{"$regex": q, "$options": "i"}},
		}
	}
	if tags != "" {
		tagList := strings.Split(tags, ",")
		for i := range tagList {
			tagList[i] = strings.TrimSpace(tagList[i])
		}
		filter["tags"] = bson.M{"$in": tagList}
	}
	if dateFrom != "" {
		if t, err := time.Parse("2006-01-02", dateFrom); err == nil {
			if filter["createdAt"] == nil {
				filter["createdAt"] = bson.M{}
			}
			filter["createdAt"].(bson.M)["$gte"] = t
		}
	}
	if dateTo != "" {
		if t, err := time.Parse("2006-01-02", dateTo); err == nil {
			end := t.Add(24*time.Hour - time.Nanosecond)
			if filter["createdAt"] == nil {
				filter["createdAt"] = bson.M{}
			}
			filter["createdAt"].(bson.M)["$lte"] = end
		}
	}
	if category != "" && category != "all" {
		filter["category"] = category
	}
	if user != "" {
		if uid, err := primitive.ObjectIDFromHex(user); err == nil {
			filter["userId"] = uid
		}
	}
	if forSale == "true" {
		filter["marketplace.forSale"] = true
	}
	if priceMin > 0 {
		filter["marketplace.price"] = bson.M{"$gte": priceMin}
	}
	if priceMax > 0 {
		if existing, ok := filter["marketplace.price"].(bson.M); ok {
			existing["$lte"] = priceMax
			filter["marketplace.price"] = existing
		} else {
			filter["marketplace.price"] = bson.M{"$lte": priceMax}
		}
	}
	if license != "" && license != "all" {
		filter["marketplace.licensing"] = license
	}

	// Build sort
	sort := bson.M{}
	switch sortBy {
	case "popular":
		sort["metrics.views"] = -1
	case "likes":
		sort["metrics.likes"] = -1
	case "price-asc":
		sort["marketplace.price"] = 1
	case "price-desc":
		sort["marketplace.price"] = -1
	case "recent":
	default:
		sort["createdAt"] = -1
	}

	// Calculate skip
	skip := (page - 1) * limit

	// Query options
	opts := options.Find()
	opts.SetSort(sort)
	opts.SetLimit(int64(limit))
	opts.SetSkip(int64(skip))

	cursor, err := h.db.Artworks().Find(context.TODO(), filter, opts)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch artworks"})
		return
	}
	defer cursor.Close(context.TODO())

	var artworks []models.Artwork
	if err = cursor.All(context.TODO(), &artworks); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to decode artworks"})
		return
	}

	if q != "" {
		go NewDiscoveryHandler(h.db).LogSearchQuery(q)
	} else if tags != "" {
		go NewDiscoveryHandler(h.db).LogSearchQuery(tags)
	}

	total, _ := h.db.Artworks().CountDocuments(context.TODO(), filter)
	result := h.enrichForViewer(c, h.populateUsernames(artworks))
	c.JSON(http.StatusOK, gin.H{
		"items":   result,
		"total":   total,
		"page":    page,
		"limit":   limit,
		"hasMore": int64(page*limit) < total,
	})
}

func (h *ArtworkHandler) GetArtwork(c *gin.Context) {
	id := c.Param("id")
	objectID, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}

	var artwork models.Artwork
	err = h.db.Artworks().FindOne(context.TODO(), bson.M{"_id": objectID}).Decode(&artwork)
	if err == mongo.ErrNoDocuments {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
		return
	} else if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
		return
	}
	if !viewerCanAccessMatureArtwork(c, artwork) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
		return
	}

	// Populate username (view count is incremented via POST /artworks/:id/view)
	h.maybeMarkVerified(&artwork)
	enriched := h.enrichForViewer(c, h.populateUsernames([]models.Artwork{artwork}))
	c.JSON(http.StatusOK, enriched[0])
}

type scoredArtwork struct {
	artwork models.Artwork
	score   int
}

// GetSimilarArtworks returns artworks similar by tags, category, palette, and pattern.
func (h *ArtworkHandler) GetSimilarArtworks(c *gin.Context) {
	objectID, err := primitive.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}

	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "8"))
	if limit < 1 {
		limit = 8
	}
	if limit > 24 {
		limit = 24
	}

	var source models.Artwork
	if err := h.db.Artworks().FindOne(context.TODO(), bson.M{"_id": objectID}).Decode(&source); err != nil {
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
			return
		}
		if !viewerCanAccessMatureArtwork(c, source) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
		return
	}

	conditions := make([]bson.M, 0, 3)
	if len(source.Tags) > 0 {
		conditions = append(conditions, bson.M{"tags": bson.M{"$in": source.Tags}})
	}
	if source.Category != "" {
		conditions = append(conditions, bson.M{"category": source.Category})
	}
	if len(source.ColorBuckets) > 0 {
		conditions = append(conditions, bson.M{"colorBuckets": bson.M{"$in": source.ColorBuckets}})
	} else if buckets := colorBucketsFromParams(source.Parameters); len(buckets) > 0 {
		conditions = append(conditions, bson.M{"colorBuckets": bson.M{"$in": buckets}})
	}
	if len(conditions) == 0 {
		conditions = append(conditions, bson.M{"isPublic": true})
	}

	filter := bson.M{
		"isPublic": true,
		"_id":      bson.M{"$ne": objectID},
		"$or":      conditions,
	}
	applyMatureContentFilter(filter, includeMatureContent(c))

	cursor, err := h.db.Artworks().Find(context.TODO(), filter, options.Find().SetLimit(120).SetSort(bson.M{"metrics.likes": -1}))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch similar artworks"})
		return
	}
	defer cursor.Close(context.TODO())

	sourcePattern := getString(source.Parameters, "pattern", "")
	sourceTagSet := make(map[string]struct{}, len(source.Tags))
	for _, t := range source.Tags {
		sourceTagSet[strings.ToLower(strings.TrimSpace(t))] = struct{}{}
	}
	sourceBuckets := source.ColorBuckets
	if len(sourceBuckets) == 0 {
		sourceBuckets = colorBucketsFromParams(source.Parameters)
	}
	sourceBucketSet := make(map[int]struct{}, len(sourceBuckets))
	for _, b := range sourceBuckets {
		sourceBucketSet[b] = struct{}{}
	}

	var ranked []scoredArtwork
	for cursor.Next(context.TODO()) {
		var candidate models.Artwork
		if cursor.Decode(&candidate) != nil {
			continue
		}
		score := similarityScore(source, candidate, sourceTagSet, sourceBucketSet, sourcePattern)
		if score > 0 {
			ranked = append(ranked, scoredArtwork{artwork: candidate, score: score})
		}
	}

	sortScoredArtworks(ranked)

	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	out := make([]models.Artwork, len(ranked))
	for i, s := range ranked {
		out[i] = s.artwork
	}

	result := h.enrichForViewer(c, h.populateUsernames(out))
	c.JSON(http.StatusOK, result)
}

func similarityScore(source, candidate models.Artwork, sourceTags map[string]struct{}, sourceBuckets map[int]struct{}, sourcePattern string) int {
	score := 0
	for _, t := range candidate.Tags {
		if _, ok := sourceTags[strings.ToLower(strings.TrimSpace(t))]; ok {
			score += 12
		}
	}
	if source.Category != "" && candidate.Category == source.Category {
		score += 15
	}
	cBuckets := candidate.ColorBuckets
	if len(cBuckets) == 0 {
		cBuckets = colorBucketsFromParams(candidate.Parameters)
	}
	for _, b := range cBuckets {
		if _, ok := sourceBuckets[b]; ok {
			score += 8
		}
	}
	if sourcePattern != "" && getString(candidate.Parameters, "pattern", "") == sourcePattern {
		score += 10
	}
	if candidate.UserID == source.UserID {
		score -= 3
	}
	return score
}

func sortScoredArtworks(items []scoredArtwork) {
	for i := 0; i < len(items); i++ {
		for j := i + 1; j < len(items); j++ {
			if items[j].score > items[i].score {
				items[i], items[j] = items[j], items[i]
			}
		}
	}
}

// RecordArtworkView increments views once per viewer per artwork (per browser session on client).
func (h *ArtworkHandler) RecordArtworkView(c *gin.Context) {
	objectID, err := primitive.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}

	var artwork models.Artwork
	if err := h.db.Artworks().FindOne(context.TODO(), bson.M{"_id": objectID}).Decode(&artwork); err != nil {
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
		return
	}

	viewerKey := h.viewerKey(c)
	result, err := h.db.ArtworkViews().UpdateOne(
		context.TODO(),
		bson.M{"artworkId": objectID, "viewerKey": viewerKey},
		bson.M{"$setOnInsert": bson.M{
			"artworkId": objectID,
			"viewerKey": viewerKey,
			"createdAt": time.Now(),
		}},
		options.Update().SetUpsert(true),
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to record view"})
		return
	}

	counted := result.UpsertedCount > 0
	if counted {
		_, _ = h.db.Artworks().UpdateOne(
			context.TODO(),
			bson.M{"_id": objectID},
			bson.M{"$inc": bson.M{"metrics.views": 1}},
		)
		artwork.Metrics.Views++
	}

	h.recordRecentlyViewed(c, objectID)

	c.JSON(http.StatusOK, gin.H{
		"views":   artwork.Metrics.Views,
		"counted": counted,
	})
}

func (h *ArtworkHandler) recordRecentlyViewed(c *gin.Context, artworkID primitive.ObjectID) {
	userID, ok := c.Get("userID")
	if !ok {
		return
	}
	uid := userID.(primitive.ObjectID)
	_, _ = h.db.RecentlyViewed().UpdateOne(
		context.TODO(),
		bson.M{"userId": uid, "artworkId": artworkID},
		bson.M{
			"$set":         bson.M{"viewedAt": time.Now()},
			"$setOnInsert": bson.M{"userId": uid, "artworkId": artworkID},
		},
		options.Update().SetUpsert(true),
	)
}

func (h *ArtworkHandler) viewerKey(c *gin.Context) string {
	if userID, ok := c.Get("userID"); ok {
		return "user:" + userID.(primitive.ObjectID).Hex()
	}
	return "ip:" + c.ClientIP()
}

// GeneratePreview renders server-side art without persisting to DB.
func (h *ArtworkHandler) GeneratePreview(c *gin.Context) {
	var req models.GeneratePreviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Parameters == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "parameters are required"})
		return
	}

	uploaded, err := h.persistPreviewImage(models.CreateArtworkRequest{
		Title:      "preview",
		Parameters: req.Parameters,
		ImageData:  req.ImageData,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"previewUrl": uploaded.URL,
		"publicId":   uploaded.PublicID,
	})
}

// DeletePreview removes a temporary server-generated preview from Cloudinary.
func (h *ArtworkHandler) DeletePreview(c *gin.Context) {
	if h.cloudinary == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Cloudinary service is not initialized"})
		return
	}

	var req struct {
		PublicID string `json:"publicId"`
		URL      string `json:"url"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	publicID := strings.TrimSpace(req.PublicID)
	if publicID == "" && strings.TrimSpace(req.URL) != "" {
		publicID = cloudinary.PublicIDFromURL(req.URL)
	}
	if publicID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "publicId or url required"})
		return
	}

	if err := h.cloudinary.DeleteByPublicID(context.TODO(), publicID); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

func (h *ArtworkHandler) CreateArtwork(c *gin.Context) {
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	var req models.CreateArtworkRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	duplicateHash, err := artworkDuplicateHash(req.Parameters)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork parameters"})
		return
	}
	if !req.AllowDuplicate {
		if match, err := h.findExactDuplicate(c.Request.Context(), userID.(primitive.ObjectID), duplicateHash); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check for duplicate artwork"})
			return
		} else if match != nil {
			c.JSON(http.StatusConflict, gin.H{
				"error": "An artwork with the same parameters already exists.",
				"duplicate": gin.H{
					"id": match.ID, "title": match.Title,
					"matchType": "exact", "score": 100,
				},
			})
			return
		}
	}

	imagePath, err := h.persistImage(req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to persist image: " + err.Error()})
		return
	}

	var remixOfID *primitive.ObjectID
	if strings.TrimSpace(req.RemixOf) != "" {
		if oid, err := primitive.ObjectIDFromHex(req.RemixOf); err == nil {
			remixOfID = &oid
		}
	}

	artwork := models.Artwork{
		Title:        req.Title,
		Description:  req.Description,
		UserID:       userID.(primitive.ObjectID),
		Parameters:   req.Parameters,
		ColorBuckets: colorBucketsFromParams(req.Parameters),
		Tags:         req.Tags,
		IsPublic:     req.IsPublic,
		IsMature:     req.IsMature,
		Category:     req.Category,
		RemixOfID:    remixOfID,
		Marketplace:  req.Marketplace,
		IsFeatured:   false,
		IsVerified:   false,
		ImageURL:     imagePath,
		PreviewURL:   imagePath,
		Metrics: models.ArtworkMetrics{
			Views:     0,
			Likes:     0,
			Comments:  0,
			Bookmarks: 0,
		},
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
		DuplicateHash: duplicateHash,
	}

	result, err := h.db.Artworks().InsertOne(context.TODO(), artwork)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create artwork"})
		return
	}

	artwork.ID = result.InsertedID.(primitive.ObjectID)
	enriched := h.enrichForViewer(c, h.populateUsernames([]models.Artwork{artwork}))
	c.JSON(http.StatusCreated, enriched[0])
}

type duplicateArtworkMatch struct {
	ID        primitive.ObjectID `json:"id"`
	Title     string             `json:"title"`
	MatchType string             `json:"matchType"`
	Score     int                `json:"score"`
}

func artworkDuplicateHash(parameters map[string]any) (string, error) {
	canonical, err := json.Marshal(parameters)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

func (h *ArtworkHandler) findExactDuplicate(ctx context.Context, userID primitive.ObjectID, hash string) (*models.Artwork, error) {
	var artwork models.Artwork
	err := h.db.Artworks().FindOne(ctx, bson.M{
		"userId":        userID,
		"duplicateHash": hash,
	}, options.FindOne().SetSort(bson.D{{Key: "createdAt", Value: -1}})).Decode(&artwork)
	if err == nil {
		return &artwork, nil
	}
	if !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, err
	}

	cursor, err := h.db.Artworks().Find(
		ctx,
		bson.M{"userId": userID, "duplicateHash": bson.M{"$exists": false}},
		options.Find().SetLimit(100).SetSort(bson.D{{Key: "createdAt", Value: -1}}),
	)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	for cursor.Next(ctx) {
		var candidate models.Artwork
		if err := cursor.Decode(&candidate); err != nil {
			continue
		}
		candidateHash, err := artworkDuplicateHash(candidate.Parameters)
		if err == nil && candidateHash == hash {
			return &candidate, nil
		}
	}
	return nil, nil
}

func (h *ArtworkHandler) CheckDuplicateArtwork(c *gin.Context) {
	userID, exists := c.Get("userID")
	ownerID, ok := userID.(primitive.ObjectID)
	if !exists || !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	var req struct {
		Parameters map[string]any `json:"parameters" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	hash, err := artworkDuplicateHash(req.Parameters)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork parameters"})
		return
	}
	exact, err := h.findExactDuplicate(c.Request.Context(), ownerID, hash)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check for duplicate artwork"})
		return
	}
	matches := make([]duplicateArtworkMatch, 0)
	if exact != nil {
		matches = append(matches, duplicateArtworkMatch{
			ID: exact.ID, Title: exact.Title, MatchType: "exact", Score: 100,
		})
		c.JSON(http.StatusOK, gin.H{"matches": matches})
		return
	}

	cursor, err := h.db.Artworks().Find(
		c.Request.Context(),
		bson.M{"userId": ownerID},
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(100),
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check similar artwork"})
		return
	}
	defer cursor.Close(c.Request.Context())

	for cursor.Next(c.Request.Context()) {
		var candidate models.Artwork
		if err := cursor.Decode(&candidate); err != nil {
			continue
		}
		score := duplicateParameterSimilarity(req.Parameters, candidate.Parameters)
		if score >= 85 {
			matchType := "similar"
			matches = append(matches, duplicateArtworkMatch{
				ID: candidate.ID, Title: candidate.Title, MatchType: matchType, Score: score,
			})
		}
	}
	c.JSON(http.StatusOK, gin.H{"matches": matches})
}

func duplicateParameterSimilarity(source, candidate map[string]any) int {
	if len(source) == 0 || len(candidate) == 0 {
		return 0
	}
	sourcePattern := getString(source, "pattern", "")
	candidatePattern := getString(candidate, "pattern", "")
	if sourcePattern != "" && candidatePattern == sourcePattern {
		// Strong parameter-base match for the deterministic generator.
		score := 85
		sourceSeed := getInt(source, "seed", -1)
		candidateSeed := getInt(candidate, "seed", -1)
		if sourceSeed >= 0 && sourceSeed == candidateSeed {
			score += 10
		}
		sourceComplexity := getInt(source, "complexity", -1)
		candidateComplexity := getInt(candidate, "complexity", -1)
		if sourceComplexity >= 0 && sourceComplexity == candidateComplexity {
			score += 5
		}
		if score > 100 {
			score = 100
		}
		return score
	}
	return 0
}

func (h *ArtworkHandler) persistImage(req models.CreateArtworkRequest) (string, error) {
	ctx := context.Background()

	if h.cloudinary == nil {
		return "", fmt.Errorf("Cloudinary service is not initialized")
	}

	var imageData []byte
	var err error

	if strings.TrimSpace(req.ImageData) != "" {
		// Decode base64 image data
		imageData, err = generator.DecodeBase64ToBytes(req.ImageData)
		if err != nil {
			return "", err
		}
	} else {
		// Generate image server-side
		params := generator.Params{
			Colors:     extractColors(req.Parameters),
			Pattern:    getString(req.Parameters, "pattern", "random"),
			Complexity: getInt(req.Parameters, "complexity", 5),
			Seed:       int64(getInt(req.Parameters, "seed", int(time.Now().Unix()))),
		}
		imageData, err = generator.GeneratePNGBytes(params)
		if err != nil {
			return "", err
		}
	}

	uploaded, err := h.cloudinary.UploadImage(ctx, imageData, "artworks")
	if err != nil {
		return "", err
	}
	return uploaded.URL, nil
}

func (h *ArtworkHandler) persistPreviewImage(req models.CreateArtworkRequest) (cloudinary.UploadResult, error) {
	ctx := context.Background()
	if h.cloudinary == nil {
		return cloudinary.UploadResult{}, fmt.Errorf("Cloudinary service is not initialized")
	}

	var imageData []byte
	var err error

	if strings.TrimSpace(req.ImageData) != "" {
		imageData, err = generator.DecodeBase64ToBytes(req.ImageData)
		if err != nil {
			return cloudinary.UploadResult{}, err
		}
	} else {
		params := generator.Params{
			Colors:     extractColors(req.Parameters),
			Pattern:    getString(req.Parameters, "pattern", "random"),
			Complexity: getInt(req.Parameters, "complexity", 5),
			Seed:       int64(getInt(req.Parameters, "seed", int(time.Now().Unix()))),
		}
		imageData, err = generator.GeneratePNGBytes(params)
		if err != nil {
			return cloudinary.UploadResult{}, err
		}
	}

	return h.cloudinary.UploadImage(ctx, imageData, cloudinary.PreviewFolder)
}

func colorBucketsFromParams(params map[string]any) []int {
	return colorsearch.BucketsFromHexColors(extractColors(params))
}

func extractColors(params map[string]any) []string {
	val, ok := params["colors"]
	if !ok {
		return []string{"#000000", "#ffffff"}
	}
	var colors []string
	switch v := val.(type) {
	case []string:
		colors = v
	case []any:
		for _, c := range v {
			if s, ok := c.(string); ok {
				colors = append(colors, s)
			}
		}
	}
	if len(colors) == 0 {
		return []string{"#000000", "#ffffff"}
	}
	return colors
}

func getString(m map[string]any, key, fallback string) string {
	if val, ok := m[key]; ok {
		if s, ok := val.(string); ok && s != "" {
			return s
		}
	}
	return fallback
}

func getInt(m map[string]any, key string, fallback int) int {
	if val, ok := m[key]; ok {
		switch v := val.(type) {
		case int:
			return v
		case int32:
			return int(v)
		case int64:
			return int(v)
		case float64:
			return int(v)
		}
	}
	return fallback
}

func (h *ArtworkHandler) UpdateArtwork(c *gin.Context) {
	id := c.Param("id")
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	objectID, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}

	// Check if user owns the artwork
	var artwork models.Artwork
	err = h.db.Artworks().FindOne(context.TODO(), bson.M{
		"_id":    objectID,
		"userId": userID,
	}).Decode(&artwork)
	if err == mongo.ErrNoDocuments {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found or not owned by user"})
		return
	}

	var req models.CreateArtworkRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	duplicateHash, err := artworkDuplicateHash(req.Parameters)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork parameters"})
		return
	}

	changed := artwork.Title != req.Title ||
		artwork.Description != req.Description ||
		artwork.IsPublic != req.IsPublic ||
		artwork.IsMature != req.IsMature ||
		artwork.Category != req.Category ||
		artwork.DuplicateHash != duplicateHash ||
		!reflect.DeepEqual(artwork.Parameters, req.Parameters) ||
		!reflect.DeepEqual(artwork.Tags, req.Tags) ||
		!reflect.DeepEqual(artwork.Marketplace, req.Marketplace)

	now := time.Now()
	if changed {
		if err := h.createArtworkVersion(c.Request.Context(), artwork); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save artwork history"})
			return
		}
	}

	update := bson.M{
		"$set": bson.M{
			"title":         req.Title,
			"description":   req.Description,
			"parameters":    req.Parameters,
			"colorBuckets":  colorBucketsFromParams(req.Parameters),
			"tags":          req.Tags,
			"isPublic":      req.IsPublic,
			"isMature":      req.IsMature,
			"marketplace":   req.Marketplace,
			"category":      req.Category,
			"duplicateHash": duplicateHash,
			"updatedAt":     now,
		},
	}

	_, err = h.db.Artworks().UpdateOne(context.TODO(), bson.M{"_id": objectID}, update)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update artwork"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Artwork updated successfully"})
}

const maxArtworkVersions = 50

func artworkVersionFrom(artwork models.Artwork, version int) models.ArtworkVersion {
	return models.ArtworkVersion{
		ArtworkID:   artwork.ID,
		UserID:      artwork.UserID,
		Version:     version,
		Title:       artwork.Title,
		Description: artwork.Description,
		Parameters:  artwork.Parameters,
		Tags:        artwork.Tags,
		ImageURL:    artwork.ImageURL,
		PreviewURL:  artwork.PreviewURL,
		IsPublic:    artwork.IsPublic,
		IsMature:    artwork.IsMature,
		Category:    artwork.Category,
		Marketplace: artwork.Marketplace,
		CreatedAt:   time.Now(),
	}
}

func (h *ArtworkHandler) createArtworkVersion(ctx context.Context, artwork models.Artwork) error {
	count, err := h.db.ArtworkVersions().CountDocuments(ctx, bson.M{"artworkId": artwork.ID})
	if err != nil {
		return err
	}
	version := int(count) + 1
	snapshot := artworkVersionFrom(artwork, version)
	if _, err := h.db.ArtworkVersions().InsertOne(ctx, snapshot); err != nil {
		return err
	}

	cursor, err := h.db.ArtworkVersions().Find(
		ctx,
		bson.M{"artworkId": artwork.ID},
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetSkip(maxArtworkVersions),
	)
	if err != nil {
		return nil
	}
	defer cursor.Close(ctx)
	var oldVersions []models.ArtworkVersion
	if err := cursor.All(ctx, &oldVersions); err != nil {
		return nil
	}
	ids := make([]primitive.ObjectID, 0, len(oldVersions))
	for _, oldVersion := range oldVersions {
		ids = append(ids, oldVersion.ID)
	}
	if len(ids) > 0 {
		_, _ = h.db.ArtworkVersions().DeleteMany(ctx, bson.M{"_id": bson.M{"$in": ids}})
	}
	return nil
}

func (h *ArtworkHandler) GetArtworkVersions(c *gin.Context) {
	artworkID, err := primitive.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}
	userID, exists := c.Get("userID")
	ownerID, ok := userID.(primitive.ObjectID)
	if !exists || !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	var artwork models.Artwork
	if err := h.db.Artworks().FindOne(c.Request.Context(), bson.M{
		"_id": artworkID, "userId": ownerID,
	}).Decode(&artwork); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found or not owned by user"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify artwork ownership"})
		return
	}

	cursor, err := h.db.ArtworkVersions().Find(
		c.Request.Context(),
		bson.M{"artworkId": artworkID},
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(maxArtworkVersions),
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch artwork history"})
		return
	}
	defer cursor.Close(c.Request.Context())

	var versions []models.ArtworkVersion
	if err := cursor.All(c.Request.Context(), &versions); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to decode artwork history"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"versions": versions})
}

func (h *ArtworkHandler) RestoreArtworkVersion(c *gin.Context) {
	artworkID, err := primitive.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}
	versionID, err := primitive.ObjectIDFromHex(c.Param("versionId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid version ID"})
		return
	}
	userID, exists := c.Get("userID")
	ownerID, ok := userID.(primitive.ObjectID)
	if !exists || !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	var artwork models.Artwork
	if err := h.db.Artworks().FindOne(c.Request.Context(), bson.M{
		"_id": artworkID, "userId": ownerID,
	}).Decode(&artwork); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found or not owned by user"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify artwork ownership"})
		return
	}

	var version models.ArtworkVersion
	if err := h.db.ArtworkVersions().FindOne(c.Request.Context(), bson.M{
		"_id": versionID, "artworkId": artworkID, "userId": ownerID,
	}).Decode(&version); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Artwork version not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load artwork version"})
		return
	}

	if err := h.createArtworkVersion(c.Request.Context(), artwork); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to preserve current artwork state"})
		return
	}
	now := time.Now()
	result, err := h.db.Artworks().UpdateOne(c.Request.Context(), bson.M{
		"_id": artworkID, "userId": ownerID,
	}, bson.M{"$set": bson.M{
		"title":        version.Title,
		"description":  version.Description,
		"parameters":   version.Parameters,
		"colorBuckets": colorBucketsFromParams(version.Parameters),
		"tags":         version.Tags,
		"imageUrl":     version.ImageURL,
		"previewUrl":   version.PreviewURL,
		"isPublic":     version.IsPublic,
		"isMature":     version.IsMature,
		"category":     version.Category,
		"marketplace":  version.Marketplace,
		"updatedAt":    now,
	}})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to restore artwork version"})
		return
	}
	if result.MatchedCount == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found or not owned by user"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Artwork version restored"})
}

const maxBulkArtworkCount = 100
const maxBulkArtworkTagLength = 50

func (h *ArtworkHandler) BulkManageArtworks(c *gin.Context) {
	userID, exists := c.Get("userID")
	ownerID, ok := userID.(primitive.ObjectID)
	if !exists || !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	var req struct {
		IDs    []string `json:"ids" binding:"required"`
		Action string   `json:"action" binding:"required"`
		Tag    string   `json:"tag"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	artworkIDs, err := parseBulkArtworkIDs(req.IDs)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	req.Tag = strings.TrimSpace(req.Tag)
	if err := validateBulkArtworkAction(req.Action, req.Tag); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx := c.Request.Context()
	filter := bson.M{"_id": bson.M{"$in": artworkIDs}, "userId": ownerID}
	ownedCount, err := h.db.Artworks().CountDocuments(ctx, filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify artwork ownership"})
		return
	}
	if ownedCount != int64(len(artworkIDs)) {
		c.JSON(http.StatusNotFound, gin.H{"error": "One or more artworks were not found or are not owned by you"})
		return
	}

	if req.Action == "delete" {
		result, err := h.db.Artworks().DeleteMany(ctx, filter)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete selected artworks"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"affectedCount": result.DeletedCount})
		return
	}

	update := bson.M{"updatedAt": time.Now()}
	updateOperation := bson.M{}
	switch req.Action {
	case "publish":
		update["isPublic"] = true
	case "unpublish":
		update["isPublic"] = false
	case "mark_mature":
		update["isMature"] = true
	case "clear_mature":
		update["isMature"] = false
	case "add_tag":
		updateOperation["$addToSet"] = bson.M{"tags": req.Tag}
	case "remove_tag":
		updateOperation["$pull"] = bson.M{"tags": req.Tag}
	}
	updateOperation["$set"] = update
	result, err := h.db.Artworks().UpdateMany(ctx, filter, updateOperation)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update selected artworks"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"affectedCount": result.MatchedCount})
}

func (h *ArtworkHandler) ExportSelectedArtworks(c *gin.Context) {
	userID, exists := c.Get("userID")
	ownerID, ok := userID.(primitive.ObjectID)
	if !exists || !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	var req struct {
		IDs               []string `json:"ids" binding:"required"`
		Watermark         bool     `json:"watermark"`
		WatermarkText     string   `json:"watermarkText"`
		WatermarkOpacity  int      `json:"watermarkOpacity"`
		WatermarkPosition string   `json:"watermarkPosition"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	artworkIDs, err := parseBulkArtworkIDs(req.IDs)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	req.WatermarkText = strings.TrimSpace(req.WatermarkText)
	if len(req.WatermarkText) > 80 {
		req.WatermarkText = req.WatermarkText[:80]
	}
	if req.WatermarkOpacity < 10 {
		req.WatermarkOpacity = 10
	}
	if req.WatermarkOpacity > 100 {
		req.WatermarkOpacity = 100
	}
	req.WatermarkPosition = strings.ToLower(strings.TrimSpace(req.WatermarkPosition))
	if req.WatermarkPosition != "center" && req.WatermarkPosition != "bottom-left" && req.WatermarkPosition != "bottom-right" {
		req.WatermarkPosition = "bottom-right"
	}

	cursor, err := h.db.Artworks().Find(
		c.Request.Context(),
		bson.M{"_id": bson.M{"$in": artworkIDs}, "userId": ownerID},
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch selected artworks"})
		return
	}
	defer cursor.Close(c.Request.Context())

	var artworks []models.Artwork
	if err := cursor.All(c.Request.Context(), &artworks); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to decode selected artworks"})
		return
	}
	if len(artworks) != len(artworkIDs) {
		c.JSON(http.StatusNotFound, gin.H{"error": "One or more artworks were not found or are not owned by you"})
		return
	}

	var archive bytes.Buffer
	zipWriter := zip.NewWriter(&archive)
	manifest := gin.H{
		"exportedAt": time.Now().UTC(),
		"artworks":   make([]gin.H, 0, len(artworks)),
	}
	if req.Watermark {
		manifest["watermark"] = gin.H{
			"text": req.WatermarkText, "opacity": req.WatermarkOpacity,
			"position": req.WatermarkPosition,
		}
	}
	exported := manifest["artworks"].([]gin.H)
	client := &http.Client{Timeout: 30 * time.Second}

	for index, artwork := range artworks {
		imageURL := artwork.ImageURL
		if imageURL == "" {
			imageURL = artwork.PreviewURL
		}
		baseName := safeExportFilename(artwork.Title)
		if baseName == "" {
			baseName = "artwork"
		}
		filename := fmt.Sprintf("%02d-%s", index+1, baseName)

		entry := gin.H{
			"id": artwork.ID.Hex(), "title": artwork.Title,
			"description": artwork.Description, "tags": artwork.Tags,
			"parameters": artwork.Parameters, "isPublic": artwork.IsPublic,
			"isMature": artwork.IsMature, "category": artwork.Category,
			"marketplace": artwork.Marketplace,
		}
		metadataJSON, err := json.MarshalIndent(entry, "", "  ")
		if err == nil {
			if writer, err := zipWriter.Create(filename + ".json"); err == nil {
				_, _ = writer.Write(metadataJSON)
			}
		}

		if imageURL == "" {
			entry["image"] = gin.H{"exported": false, "reason": "No image URL"}
		} else if response, err := client.Get(imageURL); err != nil {
			entry["image"] = gin.H{"exported": false, "reason": "Image download failed"}
		} else {
			defer response.Body.Close()
			if response.StatusCode < 200 || response.StatusCode >= 300 {
				entry["image"] = gin.H{"exported": false, "reason": fmt.Sprintf("Image URL returned %d", response.StatusCode)}
			} else {
				extension := exportImageExtension(response.Header.Get("Content-Type"), imageURL)
				imageBytes, readErr := io.ReadAll(response.Body)
				response.Body.Close()
				if readErr != nil || len(imageBytes) == 0 {
					entry["image"] = gin.H{"exported": false, "reason": "Image download was incomplete"}
				} else {
					exportBytes := imageBytes
					if req.Watermark && req.WatermarkText != "" {
						watermarked, watermarkErr := addRasterWatermark(imageBytes, req.WatermarkText, req.WatermarkOpacity, req.WatermarkPosition)
						if watermarkErr != nil {
							entry["watermark"] = gin.H{"applied": false, "reason": watermarkErr.Error()}
							entry["image"] = gin.H{"exported": false, "reason": "Watermark could not be applied"}
							exported = append(exported, entry)
							continue
						}
						exportBytes = watermarked
						extension = ".png"
						entry["watermark"] = gin.H{"applied": true}
					}
					writer, err := zipWriter.Create(filename + extension)
					if err == nil {
						written, copyErr := writer.Write(exportBytes)
						entry["image"] = gin.H{
							"exported": copyErr == nil && written > 0,
							"filename": filename + extension,
						}
						if copyErr != nil || written == 0 {
							entry["image"] = gin.H{"exported": false, "reason": "Could not write archive image"}
						}
					} else {
						entry["image"] = gin.H{"exported": false, "reason": "Could not create archive entry"}
					}
				}
				if entry["image"] == nil {
					entry["image"] = gin.H{"exported": false, "reason": "Could not create archive entry"}
				}
			}
		}
		exported = append(exported, entry)
	}
	manifest["artworks"] = exported
	manifestJSON, err := json.MarshalIndent(manifest, "", "  ")
	if err == nil {
		if writer, err := zipWriter.Create("manifest.json"); err == nil {
			_, _ = writer.Write(manifestJSON)
		}
	}
	if err := zipWriter.Close(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create export archive"})
		return
	}

	c.Header("Content-Disposition", `attachment; filename="artworks-export.zip"`)
	c.Data(http.StatusOK, "application/zip", archive.Bytes())
}

func addRasterWatermark(data []byte, text string, opacity int, position string) ([]byte, error) {
	var source image.Image
	if decoded, pngErr := png.Decode(bytes.NewReader(data)); pngErr == nil {
		source = decoded
	} else if decoded, jpegErr := jpeg.Decode(bytes.NewReader(data)); jpegErr == nil {
		source = decoded
	} else if decoded, gifErr := gif.Decode(bytes.NewReader(data)); gifErr == nil {
		source = decoded
	} else if decoded, webpErr := webp.Decode(bytes.NewReader(data)); webpErr == nil {
		source = decoded
	} else {
		return nil, fmt.Errorf("unsupported raster format")
	}

	bounds := source.Bounds()
	output := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(output, output.Bounds(), source, bounds.Min, draw.Src)

	alpha := uint8((opacity * 255) / 100)
	watermarkColor := color.NRGBA{R: 255, G: 255, B: 255, A: alpha}
	scale := 2
	if bounds.Dx() > 1000 {
		scale = 4
	}
	text = strings.ToUpper(strings.TrimSpace(text))
	charWidth := 6 * scale
	textWidth := len([]rune(text)) * charWidth
	margin := 12 * scale
	x := bounds.Dx() - textWidth - margin
	y := bounds.Dy() - (7 * scale) - margin
	if position == "center" {
		x = (bounds.Dx() - textWidth) / 2
		y = (bounds.Dy() - 7*scale) / 2
	} else if position == "bottom-left" {
		x = margin
		y = bounds.Dy() - (7 * scale) - margin
	}
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}

	cursorX := x
	shadowOffset := scale / 2
	if shadowOffset < 1 {
		shadowOffset = 1
	}
	shadowColor := color.NRGBA{A: alpha}
	for _, char := range []rune(text) {
		drawBitmapCharacter(output, cursorX+shadowOffset, y+shadowOffset, scale, char, shadowColor)
		cursorX += charWidth
	}

	cursorX = x
	for _, char := range []rune(text) {
		drawBitmapCharacter(output, cursorX, y, scale, char, watermarkColor)
		cursorX += charWidth
	}

	var encoded bytes.Buffer
	if err := png.Encode(&encoded, output); err != nil {
		return nil, err
	}
	return encoded.Bytes(), nil
}

func drawBitmapCharacter(destination *image.NRGBA, x, y, scale int, char rune, col color.NRGBA) {
	pattern, supported := watermarkGlyphs[char]
	if !supported {
		pattern = watermarkGlyphs['?']
	}
	for row, line := range pattern {
		for column, pixel := range line {
			if pixel != '1' {
				continue
			}
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					px := x + column*scale + dx
					py := y + row*scale + dy
					if px >= destination.Bounds().Min.X && px < destination.Bounds().Max.X &&
						py >= destination.Bounds().Min.Y && py < destination.Bounds().Max.Y {
						original := destination.NRGBAAt(px, py)
						alpha := uint32(col.A)
						inverseAlpha := uint32(255 - col.A)
						destination.SetNRGBA(px, py, color.NRGBA{
							R: uint8((uint32(col.R)*alpha + uint32(original.R)*inverseAlpha) / 255),
							G: uint8((uint32(col.G)*alpha + uint32(original.G)*inverseAlpha) / 255),
							B: uint8((uint32(col.B)*alpha + uint32(original.B)*inverseAlpha) / 255),
							A: original.A,
						})
					}
				}
			}
		}
	}
}

var watermarkGlyphs = map[rune][7]string{
	'A':  {"01110", "10001", "10001", "11111", "10001", "10001", "10001"},
	'B':  {"11110", "10001", "10001", "11110", "10001", "10001", "11110"},
	'C':  {"01111", "10000", "10000", "10000", "10000", "10000", "01111"},
	'D':  {"11110", "10001", "10001", "10001", "10001", "10001", "11110"},
	'E':  {"11111", "10000", "10000", "11110", "10000", "10000", "11111"},
	'F':  {"11111", "10000", "10000", "11110", "10000", "10000", "10000"},
	'G':  {"01111", "10000", "10000", "10111", "10001", "10001", "01111"},
	'H':  {"10001", "10001", "10001", "11111", "10001", "10001", "10001"},
	'I':  {"11111", "00100", "00100", "00100", "00100", "00100", "11111"},
	'J':  {"00111", "00010", "00010", "00010", "10010", "10010", "01100"},
	'K':  {"10001", "10010", "10100", "11000", "10100", "10010", "10001"},
	'L':  {"10000", "10000", "10000", "10000", "10000", "10000", "11111"},
	'M':  {"10001", "11011", "10101", "10101", "10001", "10001", "10001"},
	'N':  {"10001", "11001", "10101", "10011", "10001", "10001", "10001"},
	'O':  {"01110", "10001", "10001", "10001", "10001", "10001", "01110"},
	'P':  {"11110", "10001", "10001", "11110", "10000", "10000", "10000"},
	'Q':  {"01110", "10001", "10001", "10001", "10101", "10010", "01101"},
	'R':  {"11110", "10001", "10001", "11110", "10100", "10010", "10001"},
	'S':  {"01111", "10000", "10000", "01110", "00001", "00001", "11110"},
	'T':  {"11111", "00100", "00100", "00100", "00100", "00100", "00100"},
	'U':  {"10001", "10001", "10001", "10001", "10001", "10001", "01110"},
	'V':  {"10001", "10001", "10001", "10001", "10001", "01010", "00100"},
	'W':  {"10001", "10001", "10001", "10101", "10101", "10101", "01010"},
	'X':  {"10001", "10001", "01010", "00100", "01010", "10001", "10001"},
	'Y':  {"10001", "10001", "01010", "00100", "00100", "00100", "00100"},
	'Z':  {"11111", "00001", "00010", "00100", "01000", "10000", "11111"},
	'0':  {"01110", "10001", "10011", "10101", "11001", "10001", "01110"},
	'1':  {"00100", "01100", "00100", "00100", "00100", "00100", "01110"},
	'2':  {"01110", "10001", "00001", "00010", "00100", "01000", "11111"},
	'3':  {"11110", "00001", "00001", "01110", "00001", "00001", "11110"},
	'4':  {"00010", "00110", "01010", "10010", "11111", "00010", "00010"},
	'5':  {"11111", "10000", "10000", "11110", "00001", "00001", "11110"},
	'6':  {"01110", "10000", "10000", "11110", "10001", "10001", "01110"},
	'7':  {"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
	'8':  {"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
	'9':  {"01110", "10001", "10001", "01111", "00001", "00001", "01110"},
	'\'': {"00100", "00100", "00000", "00000", "00000", "00000", "00000"},
	'.':  {"00000", "00000", "00000", "00000", "00000", "00110", "00110"},
	',':  {"00000", "00000", "00000", "00000", "00110", "00110", "00100"},
	'-':  {"00000", "00000", "00000", "11111", "00000", "00000", "00000"},
	'_':  {"00000", "00000", "00000", "00000", "00000", "00000", "11111"},
	'!':  {"00100", "00100", "00100", "00100", "00100", "00000", "00100"},
	'?':  {"01110", "10001", "00001", "00010", "00100", "00000", "00100"},
	' ':  {"00000", "00000", "00000", "00000", "00000", "00000", "00000"},
}

func safeExportFilename(title string) string {
	title = strings.ToLower(strings.TrimSpace(title))
	title = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(title, "-")
	title = strings.Trim(title, "-")
	if len(title) > 60 {
		title = title[:60]
		title = strings.Trim(title, "-")
	}
	return title
}

func exportImageExtension(contentType, imageURL string) string {
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/svg+xml":
		return ".svg"
	}
	lowerURL := strings.ToLower(imageURL)
	for _, extension := range []string{".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg"} {
		if strings.Contains(lowerURL, extension) {
			return extension
		}
	}
	return ".img"
}

func parseBulkArtworkIDs(ids []string) ([]primitive.ObjectID, error) {
	if len(ids) == 0 || len(ids) > maxBulkArtworkCount {
		return nil, fmt.Errorf("select between 1 and %d artworks", maxBulkArtworkCount)
	}
	parsed := make([]primitive.ObjectID, 0, len(ids))
	seen := make(map[primitive.ObjectID]struct{}, len(ids))
	for _, id := range ids {
		objectID, err := primitive.ObjectIDFromHex(strings.TrimSpace(id))
		if err != nil {
			return nil, fmt.Errorf("invalid artwork ID")
		}
		if _, exists := seen[objectID]; exists {
			return nil, fmt.Errorf("duplicate artwork IDs are not allowed")
		}
		seen[objectID] = struct{}{}
		parsed = append(parsed, objectID)
	}
	return parsed, nil
}

func validateBulkArtworkAction(action, tag string) error {
	switch action {
	case "publish", "unpublish", "mark_mature", "clear_mature", "delete":
		if tag != "" {
			return fmt.Errorf("tag may only be set for add_tag or remove_tag")
		}
	case "add_tag", "remove_tag":
		if tag == "" || len(tag) > maxBulkArtworkTagLength {
			return fmt.Errorf("tag must be between 1 and %d characters", maxBulkArtworkTagLength)
		}
	default:
		return fmt.Errorf("action must be publish, unpublish, mark_mature, clear_mature, add_tag, remove_tag, or delete")
	}
	return nil
}

func (h *ArtworkHandler) DeleteArtwork(c *gin.Context) {
	id := c.Param("id")
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	objectID, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}

	// Delete artwork (only if user owns it)
	result, err := h.db.Artworks().DeleteOne(context.TODO(), bson.M{
		"_id":    objectID,
		"userId": userID,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete artwork"})
		return
	}

	if result.DeletedCount == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found or not owned by user"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Artwork deleted successfully"})
}

func (h *ArtworkHandler) LikeArtwork(c *gin.Context) {
	id := c.Param("id")
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	objectID, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}

	// Check if already liked
	count, err := h.db.Likes().CountDocuments(context.TODO(), bson.M{
		"artworkId": objectID,
		"userId":    userID,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
		return
	}

	if count > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "Already liked"})
		return
	}

	// Create like record
	like := bson.M{
		"artworkId": objectID,
		"userId":    userID,
		"createdAt": time.Now(),
	}

	_, err = h.db.Likes().InsertOne(context.TODO(), like)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to like artwork"})
		return
	}

	// Increment like count
	_, err = h.db.Artworks().UpdateOne(
		context.TODO(),
		bson.M{"_id": objectID},
		bson.M{"$inc": bson.M{"metrics.likes": 1}},
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update like count"})
		return
	}

	// Notify owner
	var art models.Artwork
	if err := h.db.Artworks().FindOne(context.TODO(), bson.M{"_id": objectID}).Decode(&art); err == nil {
		if art.UserID != userID.(primitive.ObjectID) {
			src := objectID
			h.maybeMarkVerified(&art)
			createNotificationIfAllowed(h.db, art.UserID, "like", "New like", "Someone liked your artwork: "+art.Title, &src)
		}
	}

	c.JSON(http.StatusOK, gin.H{"message": "Artwork liked successfully"})
}

func (h *ArtworkHandler) UnlikeArtwork(c *gin.Context) {
	id := c.Param("id")
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	objectID, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}

	// Delete like record
	result, err := h.db.Likes().DeleteOne(context.TODO(), bson.M{
		"artworkId": objectID,
		"userId":    userID,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to unlike artwork"})
		return
	}

	if result.DeletedCount == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Like not found"})
		return
	}

	// Decrement like count
	_, err = h.db.Artworks().UpdateOne(
		context.TODO(),
		bson.M{"_id": objectID},
		bson.M{"$inc": bson.M{"metrics.likes": -1}},
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update like count"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Artwork unliked successfully"})
}

func (h *ArtworkHandler) GetFeaturedArtworks(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))

	opts := options.Find()
	opts.SetLimit(int64(limit))
	opts.SetSort(bson.M{"createdAt": -1})

	filter := bson.M{
		"isPublic":   true,
		"isFeatured": true,
	}
	applyMatureContentFilter(filter, includeMatureContent(c))
	cursor, err := h.db.Artworks().Find(context.TODO(), filter, opts)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch featured artworks"})
		return
	}
	defer cursor.Close(context.TODO())

	var artworks []models.Artwork
	if err = cursor.All(context.TODO(), &artworks); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to decode artworks"})
		return
	}

	// Populate username for each artwork
	result := h.enrichForViewer(c, h.populateUsernames(artworks))
	c.JSON(http.StatusOK, result)
}

func (h *ArtworkHandler) GetTrendingArtworks(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))

	opts := options.Find()
	opts.SetLimit(int64(limit))
	opts.SetSort(bson.M{"metrics.views": -1})

	filter := bson.M{
		"isPublic": true,
	}
	applyMatureContentFilter(filter, includeMatureContent(c))
	cursor, err := h.db.Artworks().Find(context.TODO(), filter, opts)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch trending artworks"})
		return
	}
	defer cursor.Close(context.TODO())

	var artworks []models.Artwork
	if err = cursor.All(context.TODO(), &artworks); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to decode artworks"})
		return
	}

	result := h.enrichForViewer(c, h.populateUsernames(artworks))
	c.JSON(http.StatusOK, result)
}

func (h *ArtworkHandler) SearchArtworks(c *gin.Context) {
	query := c.Query("q")
	if query == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Search query required"})
		return
	}

	// Simple text search (in production, use MongoDB text search or Atlas Search)
	filter := bson.M{
		"isPublic": true,
		"$or": []bson.M{
			{"title": bson.M{"$regex": query, "$options": "i"}},
			{"description": bson.M{"$regex": query, "$options": "i"}},
			{"tags": bson.M{"$in": []string{query}}},
		},
	}
	applyMatureContentFilter(filter, includeMatureContent(c))

	cursor, err := h.db.Artworks().Find(context.TODO(), filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Search failed"})
		return
	}
	defer cursor.Close(context.TODO())

	var artworks []models.Artwork
	if err = cursor.All(context.TODO(), &artworks); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to decode search results"})
		return
	}

	result := h.enrichForViewer(c, h.populateUsernames(artworks))
	c.JSON(http.StatusOK, result)
}

// SearchArtworksByColor finds public artworks whose palette is close to the query color (hex).
func (h *ArtworkHandler) SearchArtworksByColor(c *gin.Context) {
	colorHex := strings.TrimSpace(c.Query("color"))
	if colorHex == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "color query parameter required (hex, e.g. #FF6B6B)"})
		return
	}
	if !strings.HasPrefix(colorHex, "#") {
		colorHex = "#" + colorHex
	}

	tolerance, _ := strconv.ParseFloat(c.DefaultQuery("tolerance", "35"), 64)
	if tolerance < 5 {
		tolerance = 5
	}
	if tolerance > 90 {
		tolerance = 90
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	centerHue, ok := colorsearch.HueDegrees(colorHex)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid color hex"})
		return
	}

	bucketFilter := colorsearch.NeighborBuckets(centerHue, tolerance)
	filter := bson.M{
		"isPublic": true,
		"$or": []bson.M{
			{"colorBuckets": bson.M{"$in": bucketFilter}},
			{"parameters.colors": bson.M{"$exists": true}},
		},
	}
	applyMatureContentFilter(filter, includeMatureContent(c))

	cursor, err := h.db.Artworks().Find(context.TODO(), filter, options.Find().SetSort(bson.M{"createdAt": -1}))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Search failed"})
		return
	}
	defer cursor.Close(context.TODO())

	var matched []models.Artwork
	for cursor.Next(context.TODO()) {
		var artwork models.Artwork
		if cursor.Decode(&artwork) != nil {
			continue
		}
		palette := extractColors(artwork.Parameters)
		if len(artwork.ColorBuckets) == 0 && len(palette) > 0 {
			// Legacy documents without indexed buckets
			if !colorsearch.MatchesPalette(colorHex, palette, tolerance) {
				continue
			}
		} else if len(palette) > 0 {
			if !colorsearch.MatchesPalette(colorHex, palette, tolerance) {
				continue
			}
		} else {
			continue
		}
		matched = append(matched, artwork)
	}

	total := int64(len(matched))
	skip := (page - 1) * limit
	end := skip + limit
	if skip > len(matched) {
		skip = len(matched)
	}
	if end > len(matched) {
		end = len(matched)
	}
	pageItems := matched[skip:end]

	result := h.enrichForViewer(c, h.populateUsernames(pageItems))
	c.JSON(http.StatusOK, gin.H{
		"items":     result,
		"total":     total,
		"page":      page,
		"limit":     limit,
		"hasMore":   int64(page*limit) < total,
		"color":     colorHex,
		"tolerance": tolerance,
	})
}

func (h *ArtworkHandler) GetComments(c *gin.Context) {
	artworkID := c.Param("id")
	objectID, err := primitive.ObjectIDFromHex(artworkID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}

	var artwork models.Artwork
	err = h.db.Artworks().FindOne(context.TODO(), bson.M{"_id": objectID}).Decode(&artwork)
	if err == mongo.ErrNoDocuments {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
		return
	}
	if !viewerCanAccessMatureArtwork(c, artwork) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
		return
	}

	cursor, err := h.db.Comments().Find(context.TODO(), bson.M{"artworkId": objectID}, options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch comments"})
		return
	}
	defer cursor.Close(context.TODO())

	var comments []models.Comment
	if err = cursor.All(context.TODO(), &comments); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to decode comments"})
		return
	}

	likeCounts, userLiked := h.commentLikeStats(objectID, comments, c)

	result := make([]bson.M, len(comments))
	for i, comment := range comments {
		item := bson.M{
			"_id":       comment.ID,
			"artworkId": comment.ArtworkID,
			"userId":    comment.UserID,
			"text":      comment.Text,
			"createdAt": comment.CreatedAt,
			"likes":     likeCounts[comment.ID],
			"liked":     userLiked[comment.ID],
		}
		if comment.ParentID != nil {
			item["parentId"] = *comment.ParentID
		}
		if !comment.UpdatedAt.IsZero() {
			item["updatedAt"] = comment.UpdatedAt
		}

		var user models.User
		if err := h.db.Users().FindOne(context.TODO(), bson.M{"_id": comment.UserID}).Decode(&user); err == nil {
			item["username"] = user.Username
			item["isVerified"] = user.IsVerified
		}
		result[i] = item
	}

	c.JSON(http.StatusOK, result)
}

func (h *ArtworkHandler) AddComment(c *gin.Context) {
	artworkID := c.Param("id")
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	objectID, err := primitive.ObjectIDFromHex(artworkID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}

	var req struct {
		Text     string `json:"text" binding:"required"`
		ParentID string `json:"parentId"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	commentText := strings.TrimSpace(req.Text)
	if commentText == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Comment text cannot be empty"})
		return
	}

	now := time.Now()
	comment := bson.M{
		"artworkId": objectID,
		"userId":    userID,
		"text":      commentText,
		"createdAt": now,
		"updatedAt": now,
	}

	if req.ParentID != "" {
		parentObjectID, err := primitive.ObjectIDFromHex(req.ParentID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid parent comment ID"})
			return
		}
		var parent models.Comment
		if err := h.db.Comments().FindOne(context.TODO(), bson.M{
			"_id":       parentObjectID,
			"artworkId": objectID,
		}).Decode(&parent); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Parent comment not found"})
			return
		}
		comment["parentId"] = parentObjectID
	}

	insertResult, err := h.db.Comments().InsertOne(context.TODO(), comment)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to add comment"})
		return
	}

	h.db.Artworks().UpdateOne(
		context.TODO(),
		bson.M{"_id": objectID},
		bson.M{"$inc": bson.M{"metrics.comments": 1}},
	)

	var art models.Artwork
	notified := make(map[primitive.ObjectID]bool)
	if err := h.db.Artworks().FindOne(context.TODO(), bson.M{"_id": objectID}).Decode(&art); err == nil {
		uid := userID.(primitive.ObjectID)
		if art.UserID != uid {
			src := objectID
			createNotificationIfAllowed(h.db, art.UserID, "comment", "New comment", "Someone commented on your artwork: "+art.Title, &src)
			notified[art.UserID] = true
		}
		h.notifyMentionedUsers(uid, objectID, art.Title, commentText, notified)
	}

	c.JSON(http.StatusCreated, gin.H{
		"message": "Comment added successfully",
		"id":      insertResult.InsertedID,
	})
}

func (h *ArtworkHandler) UpdateComment(c *gin.Context) {
	artworkID := c.Param("id")
	commentID := c.Param("commentId")
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	artworkObjectID, err := primitive.ObjectIDFromHex(artworkID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}

	commentObjectID, err := primitive.ObjectIDFromHex(commentID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid comment ID"})
		return
	}

	var req struct {
		Text string `json:"text" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	text := strings.TrimSpace(req.Text)
	if text == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Comment text cannot be empty"})
		return
	}

	result, err := h.db.Comments().UpdateOne(context.TODO(), bson.M{
		"_id":       commentObjectID,
		"artworkId": artworkObjectID,
		"userId":    userID,
	}, bson.M{
		"$set": bson.M{
			"text":      text,
			"updatedAt": time.Now(),
		},
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update comment"})
		return
	}
	if result.MatchedCount == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comment not found or not owned by user"})
		return
	}

	var art models.Artwork
	if err := h.db.Artworks().FindOne(context.TODO(), bson.M{"_id": artworkObjectID}).Decode(&art); err == nil {
		h.notifyMentionedUsers(userID.(primitive.ObjectID), artworkObjectID, art.Title, text, map[primitive.ObjectID]bool{})
	}

	c.JSON(http.StatusOK, gin.H{"message": "Comment updated successfully"})
}

func extractMentionUsernames(text string) []string {
	matches := mentionPattern.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		u := strings.ToLower(strings.TrimSpace(m[1]))
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

func (h *ArtworkHandler) notifyMentionedUsers(actorID primitive.ObjectID, artworkID primitive.ObjectID, artworkTitle string, text string, alreadyNotified map[primitive.ObjectID]bool) {
	if len(text) == 0 {
		return
	}
	mentions := extractMentionUsernames(text)
	if len(mentions) == 0 {
		return
	}

	actorName := "Someone"
	var actor models.User
	if err := h.db.Users().FindOne(context.TODO(), bson.M{"_id": actorID}).Decode(&actor); err == nil && strings.TrimSpace(actor.Username) != "" {
		actorName = actor.Username
	}

	src := artworkID
	for _, username := range mentions {
		var target models.User
		err := h.db.Users().FindOne(context.TODO(), bson.M{
			"username": bson.M{"$regex": "^" + regexp.QuoteMeta(username) + "$", "$options": "i"},
		}).Decode(&target)
		if err != nil || target.ID.IsZero() || target.ID == actorID || alreadyNotified[target.ID] {
			continue
		}
		createNotificationIfAllowed(
			h.db,
			target.ID,
			"mention",
			"You were mentioned",
			actorName+" mentioned you in a comment on: "+artworkTitle,
			&src,
		)
		alreadyNotified[target.ID] = true
	}
}

func (h *ArtworkHandler) DeleteComment(c *gin.Context) {
	artworkID := c.Param("id")
	commentID := c.Param("commentId")
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	artworkObjectID, err := primitive.ObjectIDFromHex(artworkID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}

	commentObjectID, err := primitive.ObjectIDFromHex(commentID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid comment ID"})
		return
	}

	var root models.Comment
	if err := h.db.Comments().FindOne(context.TODO(), bson.M{
		"_id":       commentObjectID,
		"artworkId": artworkObjectID,
		"userId":    userID,
	}).Decode(&root); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comment not found or not owned by user"})
		return
	}

	cursor, err := h.db.Comments().Find(context.TODO(), bson.M{"artworkId": artworkObjectID})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch comments"})
		return
	}
	defer cursor.Close(context.TODO())

	var allComments []models.Comment
	if err = cursor.All(context.TODO(), &allComments); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to decode comments"})
		return
	}

	idsToDelete := append([]primitive.ObjectID{commentObjectID}, collectCommentDescendants(allComments, commentObjectID)...)

	_, err = h.db.Comments().DeleteMany(context.TODO(), bson.M{"_id": bson.M{"$in": idsToDelete}})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete comment"})
		return
	}

	_, _ = h.db.CommentLikes().DeleteMany(context.TODO(), bson.M{"commentId": bson.M{"$in": idsToDelete}})

	h.db.Artworks().UpdateOne(
		context.TODO(),
		bson.M{"_id": artworkObjectID},
		bson.M{"$inc": bson.M{"metrics.comments": -int64(len(idsToDelete))}},
	)

	c.JSON(http.StatusOK, gin.H{"message": "Comment deleted successfully", "deletedCount": len(idsToDelete)})
}

func (h *ArtworkHandler) LikeComment(c *gin.Context) {
	artworkObjectID, commentObjectID, userID, ok := h.parseCommentRouteIDs(c)
	if !ok {
		return
	}

	count, err := h.db.CommentLikes().CountDocuments(context.TODO(), bson.M{
		"commentId": commentObjectID,
		"userId":    userID,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
		return
	}
	if count > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "Already liked"})
		return
	}

	_, err = h.db.CommentLikes().InsertOne(context.TODO(), bson.M{
		"commentId": commentObjectID,
		"artworkId": artworkObjectID,
		"userId":    userID,
		"createdAt": time.Now(),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to like comment"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Comment liked successfully"})
}

func (h *ArtworkHandler) UnlikeComment(c *gin.Context) {
	artworkObjectID, commentObjectID, userID, ok := h.parseCommentRouteIDs(c)
	if !ok {
		return
	}

	result, err := h.db.CommentLikes().DeleteOne(context.TODO(), bson.M{
		"commentId": commentObjectID,
		"artworkId": artworkObjectID,
		"userId":    userID,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to unlike comment"})
		return
	}
	if result.DeletedCount == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Like not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Comment unliked successfully"})
}

func (h *ArtworkHandler) parseCommentRouteIDs(c *gin.Context) (primitive.ObjectID, primitive.ObjectID, primitive.ObjectID, bool) {
	userIDVal, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return primitive.NilObjectID, primitive.NilObjectID, primitive.NilObjectID, false
	}

	artworkObjectID, err := primitive.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return primitive.NilObjectID, primitive.NilObjectID, primitive.NilObjectID, false
	}

	commentObjectID, err := primitive.ObjectIDFromHex(c.Param("commentId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid comment ID"})
		return primitive.NilObjectID, primitive.NilObjectID, primitive.NilObjectID, false
	}

	var comment models.Comment
	if err := h.db.Comments().FindOne(context.TODO(), bson.M{
		"_id":       commentObjectID,
		"artworkId": artworkObjectID,
	}).Decode(&comment); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comment not found"})
		return primitive.NilObjectID, primitive.NilObjectID, primitive.NilObjectID, false
	}

	return artworkObjectID, commentObjectID, userIDVal.(primitive.ObjectID), true
}

func (h *ArtworkHandler) commentLikeStats(artworkID primitive.ObjectID, comments []models.Comment, c *gin.Context) (map[primitive.ObjectID]int64, map[primitive.ObjectID]bool) {
	likeCounts := make(map[primitive.ObjectID]int64)
	userLiked := make(map[primitive.ObjectID]bool)
	if len(comments) == 0 {
		return likeCounts, userLiked
	}

	commentIDs := make([]primitive.ObjectID, len(comments))
	for i, comment := range comments {
		commentIDs[i] = comment.ID
		likeCounts[comment.ID] = 0
		userLiked[comment.ID] = false
	}

	cursor, err := h.db.CommentLikes().Find(context.TODO(), bson.M{
		"artworkId": artworkID,
		"commentId": bson.M{"$in": commentIDs},
	})
	if err != nil {
		return likeCounts, userLiked
	}
	defer cursor.Close(context.TODO())

	var currentUserID *primitive.ObjectID
	if userIDVal, ok := c.Get("userID"); ok {
		uid := userIDVal.(primitive.ObjectID)
		currentUserID = &uid
	}

	var likes []models.CommentLike
	if err = cursor.All(context.TODO(), &likes); err != nil {
		return likeCounts, userLiked
	}

	for _, like := range likes {
		likeCounts[like.CommentID]++
		if currentUserID != nil && like.UserID == *currentUserID {
			userLiked[like.CommentID] = true
		}
	}

	return likeCounts, userLiked
}

func collectCommentDescendants(comments []models.Comment, parentID primitive.ObjectID) []primitive.ObjectID {
	var ids []primitive.ObjectID
	for _, comment := range comments {
		if comment.ParentID != nil && *comment.ParentID == parentID {
			ids = append(ids, comment.ID)
			ids = append(ids, collectCommentDescendants(comments, comment.ID)...)
		}
	}
	return ids
}

// BookmarkArtwork adds a bookmark for the current user.
func (h *ArtworkHandler) BookmarkArtwork(c *gin.Context) {
	artworkID := c.Param("id")
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	objectID, err := primitive.ObjectIDFromHex(artworkID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}

	_, err = h.db.Bookmarks().UpdateOne(
		context.TODO(),
		bson.M{"artworkId": objectID, "userId": userID},
		bson.M{"$setOnInsert": bson.M{"artworkId": objectID, "userId": userID, "createdAt": time.Now()}},
		options.Update().SetUpsert(true),
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to bookmark"})
		return
	}

	h.db.Artworks().UpdateOne(context.TODO(), bson.M{"_id": objectID}, bson.M{"$inc": bson.M{"metrics.bookmarks": 1}})

	c.JSON(http.StatusOK, gin.H{"message": "Bookmarked"})
}

// UnbookmarkArtwork removes a bookmark for the current user.
func (h *ArtworkHandler) UnbookmarkArtwork(c *gin.Context) {
	artworkID := c.Param("id")
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}
	objectID, err := primitive.ObjectIDFromHex(artworkID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}

	result, err := h.db.Bookmarks().DeleteOne(context.TODO(), bson.M{"artworkId": objectID, "userId": userID})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to unbookmark"})
		return
	}
	if result.DeletedCount > 0 {
		h.db.Artworks().UpdateOne(context.TODO(), bson.M{"_id": objectID}, bson.M{"$inc": bson.M{"metrics.bookmarks": -1}})
	}

	c.JSON(http.StatusOK, gin.H{"message": "Removed bookmark"})
}
