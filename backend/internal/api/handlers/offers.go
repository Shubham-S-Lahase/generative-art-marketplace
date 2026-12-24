package handlers

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"generative-art-marketplace/internal/models"
	"generative-art-marketplace/pkg/database"
	marketlic "generative-art-marketplace/pkg/marketplace"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	offerStatusPending   = "pending"
	offerStatusCountered = "countered"
	offerStatusAccepted  = "accepted"
	offerStatusRejected  = "rejected"
	offerStatusWithdrawn = "withdrawn"
	offerStatusExpired   = "expired"
	offerStatusCompleted = "completed"
	offerLifetime        = 7 * 24 * time.Hour
)

type OfferHandler struct {
	db *database.MongoDB
}

func NewOfferHandler(db *database.MongoDB) *OfferHandler {
	return &OfferHandler{db: db}
}

func (h *OfferHandler) CreateOffer(c *gin.Context) {
	buyerID, ok := offerRequestUser(c)
	if !ok {
		return
	}
	artworkID, err := primitive.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid artwork ID"})
		return
	}
	var req struct {
		Amount  float64 `json:"amount"`
		License string  `json:"license" binding:"required"`
		Message string  `json:"message"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	artwork, err := offerArtworkByID(c.Request.Context(), h.db, artworkID)
	if err != nil {
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
		return
	}
	if !viewerCanAccessMatureArtwork(c, artwork) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
		return
	}
	if !artwork.IsPublic {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artwork not found"})
		return
	}
	if sameUserIDs(artwork.UserID, buyerID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Cannot make an offer on your own artwork"})
		return
	}
	if !artwork.Marketplace.ForSale || artwork.Marketplace.Price <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Artwork is not available for offers"})
		return
	}
	license := marketlic.NormalizeLicense(req.License)
	if !marketlic.LicenseAllowed(license, artwork.Marketplace.Licensing) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "License is not offered for this artwork"})
		return
	}
	if err := validateOfferAmount(req.Amount, artwork.Marketplace.Price, false); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	message, err := normalizeOfferMessage(req.Message)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	now := time.Now()
	activeCount, err := h.db.Offers().CountDocuments(c.Request.Context(), bson.M{
		"artworkId": artworkID,
		"buyerId":   buyerID,
		"status":    bson.M{"$in": []string{offerStatusPending, offerStatusCountered}},
		"expiresAt": bson.M{"$gt": now},
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check existing offers"})
		return
	}
	if activeCount > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "You already have an active offer for this artwork"})
		return
	}

	offer := models.Offer{
		ArtworkID: artworkID,
		BuyerID:   buyerID,
		SellerID:  artwork.UserID,
		Amount:    req.Amount,
		License:   license,
		Message:   message,
		Status:    offerStatusPending,
		ExpiresAt: now.Add(offerLifetime),
		CreatedAt: now,
		UpdatedAt: now,
	}
	result, err := h.db.Offers().InsertOne(c.Request.Context(), offer)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to submit offer"})
		return
	}
	offer.ID = result.InsertedID.(primitive.ObjectID)
	createNotification(h.db, artwork.UserID, "offer", "New artwork offer",
		fmt.Sprintf("A buyer offered $%.2f for %s (%s license)", offer.Amount, artwork.Title, offer.License),
		&artworkID)
	c.JSON(http.StatusCreated, offerView(offer, artwork, ""))
}

func (h *OfferHandler) ListMyOffers(c *gin.Context) {
	userID, ok := offerRequestUser(c)
	if !ok {
		return
	}
	direction := strings.ToLower(strings.TrimSpace(c.DefaultQuery("direction", "sent")))
	filter := bson.M{}
	switch direction {
	case "sent":
		filter["buyerId"] = userID
	case "received":
		filter["sellerId"] = userID
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "direction must be sent or received"})
		return
	}

	now := time.Now()
	_, err := h.db.Offers().UpdateMany(c.Request.Context(), bson.M{
		"$and": []bson.M{
			{"status": bson.M{"$in": []string{offerStatusPending, offerStatusCountered}}},
			{"expiresAt": bson.M{"$lte": now}},
			{"$or": []bson.M{{"buyerId": userID}, {"sellerId": userID}}},
		},
	}, bson.M{"$set": bson.M{"status": offerStatusExpired, "updatedAt": now}})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to refresh offer statuses"})
		return
	}

	cursor, err := h.db.Offers().Find(
		c.Request.Context(),
		filter,
		options.Find().SetSort(bson.M{"updatedAt": -1}).SetLimit(100),
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load offers"})
		return
	}
	defer cursor.Close(c.Request.Context())

	var offers []models.Offer
	if err := cursor.All(c.Request.Context(), &offers); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to decode offers"})
		return
	}

	result := make([]gin.H, 0, len(offers))
	for _, offer := range offers {
		artwork, err := offerArtworkByID(c.Request.Context(), h.db, offer.ArtworkID)
		if err != nil && err != mongo.ErrNoDocuments {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load offer artwork"})
			return
		}
		if err == nil && !viewerCanAccessMatureArtwork(c, artwork) {
			continue
		}

		counterpartyID := offer.BuyerID
		if direction == "sent" {
			counterpartyID = offer.SellerID
		}
		counterpartyName := ""
		var counterparty models.User
		if err := h.db.Users().FindOne(c.Request.Context(), bson.M{"_id": counterpartyID}).Decode(&counterparty); err == nil {
			counterpartyName = counterparty.Username
		} else if err != mongo.ErrNoDocuments {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load offer participant"})
			return
		}
		result = append(result, offerView(offer, artwork, counterpartyName))
	}
	c.JSON(http.StatusOK, result)
}

func (h *OfferHandler) RespondToOffer(c *gin.Context) {
	userID, ok := offerRequestUser(c)
	if !ok {
		return
	}
	offerID, err := primitive.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid offer ID"})
		return
	}
	var req struct {
		Action         string   `json:"action" binding:"required"`
		CounterAmount  *float64 `json:"counterAmount"`
		CounterMessage string   `json:"counterMessage"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))

	var offer models.Offer
	if err := h.db.Offers().FindOne(c.Request.Context(), bson.M{"_id": offerID}).Decode(&offer); err != nil {
		if err == mongo.ErrNoDocuments {
			c.JSON(http.StatusNotFound, gin.H{"error": "Offer not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
		return
	}
	now := time.Now()
	if (offer.Status == offerStatusPending || offer.Status == offerStatusCountered) && offerExpired(offer, now) {
		_, err := h.db.Offers().UpdateOne(c.Request.Context(), bson.M{"_id": offer.ID, "status": offer.Status},
			bson.M{"$set": bson.M{"status": offerStatusExpired, "updatedAt": now}})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to expire offer"})
			return
		}
		c.JSON(http.StatusConflict, gin.H{"error": "Offer has expired"})
		return
	}

	nextStatus, acceptedAmount, err := transitionOffer(offer, userID, req.Action)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}
	artwork, artworkErr := offerArtworkByID(c.Request.Context(), h.db, offer.ArtworkID)
	if artworkErr != nil && artworkErr != mongo.ErrNoDocuments {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load offer artwork"})
		return
	}
	if artworkErr == mongo.ErrNoDocuments {
		artwork = models.Artwork{ID: offer.ArtworkID}
	}
	updateFields := bson.M{"status": nextStatus, "updatedAt": now}
	if req.Action == "accept" || req.Action == "accept_counter" {
		if artworkErr != nil || !artwork.IsPublic || !artwork.Marketplace.ForSale ||
			!marketlic.LicenseAllowed(offer.License, artwork.Marketplace.Licensing) {
			c.JSON(http.StatusConflict, gin.H{"error": "Artwork is no longer available for sale"})
			return
		}
		updateFields["acceptedAmount"] = acceptedAmount
	}
	if req.Action == "counter" {
		if artworkErr != nil || !artwork.IsPublic || !artwork.Marketplace.ForSale ||
			!marketlic.LicenseAllowed(offer.License, artwork.Marketplace.Licensing) {
			c.JSON(http.StatusConflict, gin.H{"error": "Artwork is no longer available for sale"})
			return
		}
		if req.CounterAmount == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Counter amount is required"})
			return
		}
		if err := validateOfferAmount(*req.CounterAmount, artwork.Marketplace.Price, true); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		counterMessage, err := normalizeOfferMessage(req.CounterMessage)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		updateFields["counterAmount"] = *req.CounterAmount
		updateFields["counterMessage"] = counterMessage
		updateFields["expiresAt"] = now.Add(offerLifetime)
	}

	filter := bson.M{
		"_id": offer.ID, "status": offer.Status,
		"expiresAt": bson.M{"$gt": now},
	}
	if sameUserIDs(userID, offer.SellerID) {
		filter["sellerId"] = userID
	} else {
		filter["buyerId"] = userID
	}
	result, err := h.db.Offers().UpdateOne(c.Request.Context(), filter, bson.M{"$set": updateFields})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update offer"})
		return
	}
	if result.MatchedCount == 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "Offer was updated by another request; refresh and try again"})
		return
	}
	offer.Status = nextStatus
	offer.UpdatedAt = now
	if req.Action == "accept" || req.Action == "accept_counter" {
		offer.AcceptedAmount = acceptedAmount
	}
	if req.Action == "counter" {
		offer.CounterAmount = *req.CounterAmount
		offer.CounterMessage = strings.TrimSpace(req.CounterMessage)
		offer.ExpiresAt = now.Add(offerLifetime)
	}

	recipientID := offer.BuyerID
	if sameUserIDs(userID, offer.BuyerID) {
		recipientID = offer.SellerID
	}
	createNotification(h.db, recipientID, "offer", "Artwork offer updated",
		fmt.Sprintf("Offer for artwork was %s", nextStatus), &offer.ArtworkID)

	c.JSON(http.StatusOK, offerView(offer, artwork, ""))
}

func offerRequestUser(c *gin.Context) (primitive.ObjectID, bool) {
	userID, exists := c.Get("userID")
	id, ok := userID.(primitive.ObjectID)
	if !exists || !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return primitive.NilObjectID, false
	}
	return id, true
}

func offerArtworkByID(ctx context.Context, db *database.MongoDB, id primitive.ObjectID) (models.Artwork, error) {
	var artwork models.Artwork
	err := db.Artworks().FindOne(ctx, bson.M{"_id": id}).Decode(&artwork)
	return artwork, err
}

func offerView(offer models.Offer, artwork models.Artwork, counterpartyName string) gin.H {
	return gin.H{
		"id": offer.ID.Hex(), "artworkId": offer.ArtworkID.Hex(),
		"buyerId": offer.BuyerID.Hex(), "sellerId": offer.SellerID.Hex(),
		"amount": offer.Amount, "license": offer.License, "message": offer.Message,
		"counterAmount": offer.CounterAmount, "counterMessage": offer.CounterMessage,
		"acceptedAmount": offer.AcceptedAmount, "status": offer.Status,
		"expiresAt": offer.ExpiresAt, "createdAt": offer.CreatedAt, "updatedAt": offer.UpdatedAt,
		"counterpartyUsername": counterpartyName,
		"artwork": gin.H{
			"id": artwork.ID.Hex(), "title": artwork.Title,
			"previewUrl": artwork.PreviewURL, "imageUrl": artwork.ImageURL,
			"userId": artwork.UserID.Hex(), "marketplace": artwork.Marketplace,
		},
	}
}

func validateOfferAmount(amount, askingPrice float64, allowAskingPrice bool) error {
	if amount <= 0 {
		return fmt.Errorf("Offer amount must be greater than zero")
	}
	if askingPrice <= 0 {
		return fmt.Errorf("Artwork has an invalid asking price")
	}
	if allowAskingPrice {
		if amount > askingPrice {
			return fmt.Errorf("Counter amount must not exceed the asking price")
		}
	} else if amount >= askingPrice {
		return fmt.Errorf("Offer amount must be below the asking price")
	}
	return nil
}

func normalizeOfferMessage(message string) (string, error) {
	message = strings.TrimSpace(message)
	if len([]rune(message)) > 500 {
		return "", fmt.Errorf("Offer message must be 500 characters or fewer")
	}
	return message, nil
}

func offerExpired(offer models.Offer, now time.Time) bool {
	return !offer.ExpiresAt.After(now)
}

func transitionOffer(offer models.Offer, actorID primitive.ObjectID, action string) (string, float64, error) {
	if sameUserIDs(actorID, offer.SellerID) {
		if offer.Status != offerStatusPending {
			return "", 0, fmt.Errorf("Seller can only respond to a pending offer")
		}
		switch action {
		case "accept":
			return offerStatusAccepted, offer.Amount, nil
		case "reject":
			return offerStatusRejected, 0, nil
		case "counter":
			return offerStatusCountered, 0, nil
		default:
			return "", 0, fmt.Errorf("Unsupported seller action")
		}
	}
	if sameUserIDs(actorID, offer.BuyerID) {
		switch action {
		case "accept_counter":
			if offer.Status != offerStatusCountered || offer.CounterAmount <= 0 {
				return "", 0, fmt.Errorf("There is no counter-offer to accept")
			}
			return offerStatusAccepted, offer.CounterAmount, nil
		case "withdraw":
			if offer.Status != offerStatusPending && offer.Status != offerStatusCountered {
				return "", 0, fmt.Errorf("Only active offers can be withdrawn")
			}
			return offerStatusWithdrawn, 0, nil
		default:
			return "", 0, fmt.Errorf("Unsupported buyer action")
		}
	}
	return "", 0, fmt.Errorf("Only the buyer or seller can respond to this offer")
}

func (h *MarketplaceHandler) acceptedOffer(ctx context.Context, offerID, artworkID, buyerID primitive.ObjectID, license string) (models.Offer, error) {
	var offer models.Offer
	err := h.db.Offers().FindOne(ctx, bson.M{
		"_id": offerID, "artworkId": artworkID, "buyerId": buyerID, "status": offerStatusAccepted,
	}).Decode(&offer)
	if err != nil {
		return models.Offer{}, err
	}
	if offerExpired(offer, time.Now()) {
		return models.Offer{}, fmt.Errorf("Accepted offer has expired")
	}
	if offer.License != marketlic.NormalizeLicense(license) || offer.AcceptedAmount <= 0 {
		return models.Offer{}, fmt.Errorf("Accepted offer does not match this license")
	}
	return offer, nil
}
