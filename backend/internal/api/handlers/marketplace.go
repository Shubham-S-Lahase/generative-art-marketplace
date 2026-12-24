package handlers

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"generative-art-marketplace/internal/config"
	"generative-art-marketplace/internal/models"
	"generative-art-marketplace/pkg/database"
	marketlic "generative-art-marketplace/pkg/marketplace"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type MarketplaceHandler struct {
	db *database.MongoDB
}

const maxBatchPurchaseItems = 50

type batchPurchaseRequestItem struct {
	ArtworkID string `json:"artworkId"`
	License   string `json:"license"`
}

type batchPurchaseLine struct {
	ArtworkID primitive.ObjectID
	License   string
	Artwork   models.Artwork
	Existing  *models.Purchase
}

func NewMarketplaceHandler(db *database.MongoDB, _ *config.Config) *MarketplaceHandler {
	return &MarketplaceHandler{db: db}
}

// PurchaseArtwork records a simulated purchase (mock checkout UI on the client).
func (h *MarketplaceHandler) PurchaseArtwork(c *gin.Context) {
	userID, ok := h.requireUser(c)
	if !ok {
		return
	}
	artworkID, ok := h.parseArtworkID(c)
	if !ok {
		return
	}

	var req struct {
		License        string `json:"license" binding:"required"`
		IdempotencyKey string `json:"idempotencyKey"`
		OfferID        string `json:"offerId"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if key := strings.TrimSpace(req.IdempotencyKey); key != "" {
		var existing models.Purchase
		err := h.db.Purchases().FindOne(c.Request.Context(), bson.M{
			"idempotencyKey": key,
			"buyerId":        userID,
		}).Decode(&existing)
		if err == nil {
			if !existing.OfferID.IsZero() {
				if err := h.markOfferPurchased(c.Request.Context(), existing.OfferID, userID); err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": "Purchase exists but the accepted offer could not be updated"})
					return
				}
			}
			c.JSON(http.StatusOK, gin.H{
				"message":    "Purchase already completed",
				"amount":     existing.Amount,
				"purchase":   existing,
				"mode":       "mock",
				"idempotent": true,
			})
			return
		}
		if err != mongo.ErrNoDocuments {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
			return
		}
	}

	art, err := h.loadArtwork(artworkID)
	if err != nil {
		h.artworkError(c, err)
		return
	}
	if !viewerCanAccessMatureArtwork(c, art) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
		return
	}
	if err := h.validatePurchaseEligibility(art, userID, req.License); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var offerID primitive.ObjectID
	if strings.TrimSpace(req.OfferID) != "" {
		offerID, err = primitive.ObjectIDFromHex(strings.TrimSpace(req.OfferID))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid offer ID"})
			return
		}
	}

	purchase, err := h.completePurchase(c.Request.Context(), completePurchaseInput{
		ArtworkID:      artworkID,
		BuyerID:        userID,
		OfferID:        offerID,
		License:        req.License,
		Amount:         art.Marketplace.Price,
		TransactionRef: "mock_" + uuid.New().String(),
		IdempotencyKey: strings.TrimSpace(req.IdempotencyKey),
	})
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			c.JSON(http.StatusConflict, gin.H{"error": "Purchase already recorded"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":  "Purchase recorded",
		"amount":   purchase.Amount,
		"purchase": purchase,
		"mode":     "mock",
	})
}

func (h *MarketplaceHandler) PurchaseArtworks(c *gin.Context) {
	buyerID, ok := h.requireUser(c)
	if !ok {
		return
	}

	var req struct {
		Items          []batchPurchaseRequestItem `json:"items" binding:"required"`
		IdempotencyKey string                     `json:"idempotencyKey" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	idempotencyKey := strings.TrimSpace(req.IdempotencyKey)
	if idempotencyKey == "" || len(idempotencyKey) > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Idempotency key must be between 1 and 100 characters"})
		return
	}

	lines, err := parseBatchPurchaseItems(req.Items)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	for i := range lines {
		lineKey := batchLineIdempotencyKey(idempotencyKey, lines[i].ArtworkID)
		var existing models.Purchase
		err := h.db.Purchases().FindOne(c.Request.Context(), bson.M{
			"idempotencyKey": lineKey,
			"buyerId":        buyerID,
		}).Decode(&existing)
		if err == nil {
			if existing.ArtworkID != lines[i].ArtworkID || existing.License != lines[i].License {
				c.JSON(http.StatusConflict, gin.H{"error": "Checkout key was already used for a different purchase"})
				return
			}
			lines[i].Existing = &existing
			continue
		}
		if err != mongo.ErrNoDocuments {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
			return
		}

		artwork, err := h.loadArtwork(lines[i].ArtworkID)
		if err != nil {
			h.artworkError(c, err)
			return
		}
		if !viewerCanAccessMatureArtwork(c, artwork) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
			return
		}
		if err := h.validatePurchaseEligibility(artwork, buyerID, lines[i].License); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("%s: %s", artwork.Title, err.Error())})
			return
		}
		lines[i].Artwork = artwork
	}

	purchases := make([]models.Purchase, 0, len(lines))
	total := 0.0
	for _, line := range lines {
		purchase := line.Existing
		if purchase == nil {
			var err error
			purchase, err = h.completePurchase(c.Request.Context(), completePurchaseInput{
				ArtworkID:      line.ArtworkID,
				BuyerID:        buyerID,
				License:        line.License,
				Amount:         line.Artwork.Marketplace.Price,
				TransactionRef: "mock_" + uuid.New().String(),
				IdempotencyKey: batchLineIdempotencyKey(idempotencyKey, line.ArtworkID),
			})
			if err != nil {
				c.JSON(http.StatusConflict, gin.H{
					"error":          fmt.Sprintf("Checkout stopped after %d of %d items: %s", len(purchases), len(lines), err.Error()),
					"completedCount": len(purchases),
					"purchases":      purchases,
				})
				return
			}
		}
		purchases = append(purchases, *purchase)
		total += purchase.Amount
	}

	c.JSON(http.StatusOK, gin.H{
		"message":   "Cart purchase recorded",
		"amount":    total,
		"purchases": purchases,
		"mode":      "mock",
	})
}

// GetCheckoutQuote re-validates sale state and returns the authoritative price before pay.
func (h *MarketplaceHandler) GetCheckoutQuote(c *gin.Context) {
	userID, ok := h.requireUser(c)
	if !ok {
		return
	}
	artworkID, ok := h.parseArtworkID(c)
	if !ok {
		return
	}
	license := c.Query("license")
	if license == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "license query parameter is required"})
		return
	}

	art, err := h.loadArtwork(artworkID)
	if err != nil {
		h.artworkError(c, err)
		return
	}
	if !viewerCanAccessMatureArtwork(c, art) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
		return
	}
	if err := h.validatePurchaseEligibility(art, userID, license); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	amount := art.Marketplace.Price
	if rawOfferID := strings.TrimSpace(c.Query("offerId")); rawOfferID != "" {
		offerID, err := primitive.ObjectIDFromHex(rawOfferID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid offer ID"})
			return
		}
		offer, err := h.acceptedOffer(c.Request.Context(), offerID, artworkID, userID, license)
		if err != nil || !sameUserIDs(offer.SellerID, art.UserID) || !art.IsPublic {
			c.JSON(http.StatusConflict, gin.H{"error": "Accepted offer is unavailable"})
			return
		}
		amount = offer.AcceptedAmount
	}

	c.JSON(http.StatusOK, gin.H{
		"artworkId": art.ID,
		"title":     art.Title,
		"license":   marketlic.NormalizeLicense(license),
		"amount":    amount,
		"forSale":   art.Marketplace.ForSale,
	})
}

func (h *MarketplaceHandler) GetMyPurchases(c *gin.Context) {
	userID, ok := h.requireUser(c)
	if !ok {
		return
	}
	h.listPurchasesForBuyer(c, userID)
}

func (h *MarketplaceHandler) GetMyLicenses(c *gin.Context) {
	userID, ok := h.requireUser(c)
	if !ok {
		return
	}
	purchases, err := h.fetchPurchases(bson.M{"buyerId": userID}, 100, includeMatureContent(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load licenses"})
		return
	}
	licenses := make([]gin.H, 0, len(purchases))
	for _, p := range purchases {
		licenses = append(licenses, gin.H{
			"id":             p.ID,
			"artworkId":      p.ArtworkID,
			"license":        p.License,
			"licenseTerms":   marketlic.TermsFor(p.License),
			"amount":         p.Amount,
			"transactionRef": p.TransactionRef,
			"createdAt":      p.CreatedAt,
			"artwork":        p.Artwork,
			"canDownload":    true,
		})
	}
	c.JSON(http.StatusOK, licenses)
}

func (h *MarketplaceHandler) GetMySales(c *gin.Context) {
	userID, ok := h.requireUser(c)
	if !ok {
		return
	}

	cursor, err := h.db.Artworks().Find(context.TODO(), bson.M{"userId": userID}, options.Find().SetProjection(bson.M{"_id": 1}))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load artworks"})
		return
	}
	var owned []models.Artwork
	if err := cursor.All(context.TODO(), &owned); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load artworks"})
		return
	}
	if len(owned) == 0 {
		c.JSON(http.StatusOK, []gin.H{})
		return
	}
	ids := make([]primitive.ObjectID, len(owned))
	for i, a := range owned {
		ids[i] = a.ID
	}

	purchases, err := h.fetchPurchases(bson.M{"artworkId": bson.M{"$in": ids}}, 200, true)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load sales"})
		return
	}
	c.JSON(http.StatusOK, purchases)
}

func (h *MarketplaceHandler) GetArtworkOwnership(c *gin.Context) {
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusOK, gin.H{"owned": false})
		return
	}
	artworkID, ok := h.parseArtworkID(c)
	if !ok {
		return
	}
	uid := userID.(primitive.ObjectID)
	license, owned, err := h.buyerLicenseForArtwork(artworkID, uid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"owned":   owned,
		"license": license,
		"terms":   marketlic.TermsFor(license),
	})
}

func (h *MarketplaceHandler) DownloadArtwork(c *gin.Context) {
	userID, ok := h.requireUser(c)
	if !ok {
		return
	}
	artworkID, ok := h.parseArtworkID(c)
	if !ok {
		return
	}

	license, owned, err := h.buyerLicenseForArtwork(artworkID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
		return
	}
	if !owned {
		c.JSON(http.StatusForbidden, gin.H{"error": "Purchase required to download this artwork"})
		return
	}

	art, err := h.loadArtwork(artworkID)
	if err != nil {
		h.artworkError(c, err)
		return
	}
	if !viewerCanAccessMatureArtwork(c, art) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
		return
	}

	url := art.ImageURL
	if url == "" {
		url = art.PreviewURL
	}
	if url == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "No downloadable file for this artwork"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"downloadUrl":  url,
		"license":      license,
		"licenseTerms": marketlic.TermsFor(license),
	})
}

func parseBatchPurchaseItems(items []batchPurchaseRequestItem) ([]batchPurchaseLine, error) {
	if len(items) == 0 || len(items) > maxBatchPurchaseItems {
		return nil, fmt.Errorf("select between 1 and %d artworks", maxBatchPurchaseItems)
	}

	lines := make([]batchPurchaseLine, 0, len(items))
	seen := make(map[primitive.ObjectID]struct{}, len(items))
	for _, item := range items {
		artworkID, err := primitive.ObjectIDFromHex(strings.TrimSpace(item.ArtworkID))
		if err != nil {
			return nil, fmt.Errorf("invalid artwork ID")
		}
		if _, exists := seen[artworkID]; exists {
			return nil, fmt.Errorf("an artwork can only appear once in a checkout")
		}
		seen[artworkID] = struct{}{}

		license := marketlic.NormalizeLicense(item.License)
		if !marketlic.IsValidLicense(license) {
			return nil, fmt.Errorf("invalid license type")
		}
		lines = append(lines, batchPurchaseLine{ArtworkID: artworkID, License: license})
	}
	return lines, nil
}

func batchLineIdempotencyKey(key string, artworkID primitive.ObjectID) string {
	return key + ":" + artworkID.Hex()
}

type completePurchaseInput struct {
	ArtworkID      primitive.ObjectID
	BuyerID        primitive.ObjectID
	OfferID        primitive.ObjectID
	License        string
	Amount         float64
	TransactionRef string
	IdempotencyKey string
}

type purchaseWithArtwork struct {
	models.Purchase
	Artwork  gin.H  `json:"artwork"`
	Username string `json:"buyerUsername,omitempty"`
}

func (h *MarketplaceHandler) completePurchase(ctx context.Context, in completePurchaseInput) (*models.Purchase, error) {
	license := marketlic.NormalizeLicense(in.License)
	if !marketlic.IsValidLicense(license) {
		return nil, fmt.Errorf("invalid license type")
	}

	if in.TransactionRef != "" {
		var existing models.Purchase
		err := h.db.Purchases().FindOne(ctx, bson.M{"transactionRef": in.TransactionRef}).Decode(&existing)
		if err == nil {
			return &existing, nil
		}
		if err != mongo.ErrNoDocuments {
			return nil, err
		}
	}

	art, err := h.loadArtwork(in.ArtworkID)
	if err != nil {
		return nil, err
	}
	if err := h.validatePurchaseEligibility(art, in.BuyerID, license); err != nil {
		return nil, err
	}

	amount := in.Amount
	if !in.OfferID.IsZero() {
		offer, err := h.acceptedOffer(ctx, in.OfferID, in.ArtworkID, in.BuyerID, license)
		if err != nil {
			return nil, err
		}
		if !sameUserIDs(offer.SellerID, art.UserID) || !art.IsPublic {
			return nil, fmt.Errorf("accepted offer is unavailable")
		}
		amount = offer.AcceptedAmount
	}
	if amount <= 0 {
		amount = art.Marketplace.Price
	}

	purchase := models.Purchase{
		ArtworkID:      in.ArtworkID,
		BuyerID:        in.BuyerID,
		OfferID:        in.OfferID,
		License:        license,
		Amount:         amount,
		TransactionRef: in.TransactionRef,
		IdempotencyKey: in.IdempotencyKey,
		CreatedAt:      time.Now(),
	}
	res, err := h.db.Purchases().InsertOne(ctx, purchase)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) && in.IdempotencyKey != "" {
			var existing models.Purchase
			if findErr := h.db.Purchases().FindOne(ctx, bson.M{
				"idempotencyKey": in.IdempotencyKey,
				"buyerId":        in.BuyerID,
			}).Decode(&existing); findErr == nil {
				return &existing, nil
			}
		}
		return nil, fmt.Errorf("failed to record purchase")
	}
	purchase.ID = res.InsertedID.(primitive.ObjectID)
	if !in.OfferID.IsZero() {
		if err := h.markOfferPurchased(ctx, in.OfferID, in.BuyerID); err != nil {
			log.Printf("purchase %s recorded but offer %s could not be marked completed: %v", purchase.ID.Hex(), in.OfferID.Hex(), err)
		}
	}

	artUpdate := bson.M{
		"$inc": bson.M{"marketplace.sales": 1},
		"$set": bson.M{"updatedAt": time.Now()},
	}
	if marketlic.IsExclusiveLicense(license) || art.Marketplace.Exclusivity {
		artUpdate["$set"].(bson.M)["marketplace.forSale"] = false
	}
	_, _ = h.db.Artworks().UpdateOne(ctx, bson.M{"_id": in.ArtworkID}, artUpdate)

	if !sameUserIDs(art.UserID, in.BuyerID) {
		src := in.ArtworkID
		createNotification(h.db, art.UserID, "purchase", "Artwork purchased",
			fmt.Sprintf("%s was purchased (%s license)", art.Title, license), &src)
	}

	return &purchase, nil
}

func (h *MarketplaceHandler) markOfferPurchased(ctx context.Context, offerID, buyerID primitive.ObjectID) error {
	result, err := h.db.Offers().UpdateOne(ctx, bson.M{
		"_id": offerID, "buyerId": buyerID,
		"status": bson.M{"$in": []string{offerStatusAccepted, offerStatusCompleted}},
	}, bson.M{"$set": bson.M{"status": offerStatusCompleted, "updatedAt": time.Now()}})
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return fmt.Errorf("accepted offer not found")
	}
	return nil
}

func (h *MarketplaceHandler) validatePurchaseEligibility(art models.Artwork, buyerID primitive.ObjectID, license string) error {
	if !art.Marketplace.ForSale {
		return fmt.Errorf("artwork is not for sale")
	}
	if art.Marketplace.Price <= 0 {
		return fmt.Errorf("invalid artwork price")
	}
	if sameUserIDs(art.UserID, buyerID) {
		return fmt.Errorf("cannot purchase your own artwork")
	}
	if !marketlic.LicenseAllowed(license, art.Marketplace.Licensing) {
		return fmt.Errorf("license not offered for this artwork")
	}

	if marketlic.IsExclusiveLicense(license) || art.Marketplace.Exclusivity {
		count, err := h.db.Purchases().CountDocuments(context.TODO(), bson.M{"artworkId": art.ID})
		if err != nil {
			return fmt.Errorf("database error")
		}
		if count > 0 {
			return fmt.Errorf("artwork already sold (exclusive)")
		}
	}

	var existing models.Purchase
	err := h.db.Purchases().FindOne(context.TODO(), bson.M{
		"artworkId": art.ID,
		"buyerId":   buyerID,
	}).Decode(&existing)
	if err == nil {
		return fmt.Errorf("you already own a license for this artwork")
	}
	if err != mongo.ErrNoDocuments {
		return fmt.Errorf("database error")
	}
	return nil
}

func (h *MarketplaceHandler) buyerLicenseForArtwork(artworkID, buyerID primitive.ObjectID) (license string, owned bool, err error) {
	var p models.Purchase
	err = h.db.Purchases().FindOne(context.TODO(), bson.M{
		"artworkId": artworkID,
		"buyerId":   buyerID,
	}).Decode(&p)
	if err == mongo.ErrNoDocuments {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return p.License, true, nil
}

func (h *MarketplaceHandler) listPurchasesForBuyer(c *gin.Context, buyerID primitive.ObjectID) {
	purchases, err := h.fetchPurchases(bson.M{"buyerId": buyerID}, 100, includeMatureContent(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load purchases"})
		return
	}
	c.JSON(http.StatusOK, purchases)
}

func (h *MarketplaceHandler) fetchPurchases(filter bson.M, limit int64, includeMature bool) ([]purchaseWithArtwork, error) {
	opts := options.Find().SetSort(bson.M{"createdAt": -1}).SetLimit(limit)
	cursor, err := h.db.Purchases().Find(context.TODO(), filter, opts)
	if err != nil {
		return nil, err
	}
	var rows []models.Purchase
	if err := cursor.All(context.TODO(), &rows); err != nil {
		return nil, err
	}

	out := make([]purchaseWithArtwork, 0, len(rows))
	for _, p := range rows {
		item := purchaseWithArtwork{Purchase: p}
		var art models.Artwork
		if err := h.db.Artworks().FindOne(context.TODO(), bson.M{"_id": p.ArtworkID}).Decode(&art); err == nil {
			if art.IsMature && !includeMature {
				continue
			}
			username := ""
			var user models.User
			if err := h.db.Users().FindOne(context.TODO(), bson.M{"_id": art.UserID}).Decode(&user); err == nil {
				username = user.Username
			}
			buyerName := ""
			var buyer models.User
			if err := h.db.Users().FindOne(context.TODO(), bson.M{"_id": p.BuyerID}).Decode(&buyer); err == nil {
				buyerName = buyer.Username
			}
			item.Artwork = gin.H{
				"id":          art.ID,
				"title":       art.Title,
				"previewUrl":  art.PreviewURL,
				"imageUrl":    art.ImageURL,
				"username":    username,
				"marketplace": art.Marketplace,
			}
			item.Username = buyerName
		}
		out = append(out, item)
	}
	return out, nil
}

func (h *MarketplaceHandler) loadArtwork(id primitive.ObjectID) (models.Artwork, error) {
	var art models.Artwork
	err := h.db.Artworks().FindOne(context.TODO(), bson.M{"_id": id}).Decode(&art)
	return art, err
}

func (h *MarketplaceHandler) requireUser(c *gin.Context) (primitive.ObjectID, bool) {
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return primitive.NilObjectID, false
	}
	return userID.(primitive.ObjectID), true
}

func (h *MarketplaceHandler) parseArtworkID(c *gin.Context) (primitive.ObjectID, bool) {
	id, err := primitive.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return primitive.NilObjectID, false
	}
	return id, true
}

func (h *MarketplaceHandler) artworkError(c *gin.Context, err error) {
	if err == mongo.ErrNoDocuments {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
}

func sameUserIDs(a, b primitive.ObjectID) bool {
	return !a.IsZero() && !b.IsZero() && a.Hex() == b.Hex()
}
