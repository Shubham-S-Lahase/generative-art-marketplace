package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"generative-art-marketplace/internal/models"
	"generative-art-marketplace/pkg/database"

	"github.com/gin-gonic/gin"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const maxReviewNoteLength = 2000

type ReportHandler struct {
	db *database.MongoDB
}

type adminReport struct {
	models.Report
	ReporterUsername string `json:"reporterUsername"`
	TargetContent    string `json:"targetContent"`
	TargetURL        string `json:"targetUrl,omitempty"`
}

func NewReportHandler(db *database.MongoDB) *ReportHandler {
	return &ReportHandler{db: db}
}

func (h *ReportHandler) CreateReport(c *gin.Context) {
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	var req struct {
		TargetType string `json:"targetType" binding:"required"`
		TargetID   string `json:"targetId" binding:"required"`
		Reason     string `json:"reason" binding:"required"`
		Details    string `json:"details"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	targetType := strings.ToLower(strings.TrimSpace(req.TargetType))
	if targetType != "artwork" && targetType != "comment" && targetType != "user" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "targetType must be artwork, comment, or user"})
		return
	}

	targetOID, err := primitive.ObjectIDFromHex(req.TargetID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid targetId"})
		return
	}

	report := models.Report{
		ReporterID: userID.(primitive.ObjectID),
		TargetType: targetType,
		TargetID:   targetOID,
		Reason:     strings.TrimSpace(req.Reason),
		Details:    strings.TrimSpace(req.Details),
		CreatedAt:  time.Now(),
		Status:     "pending",
	}
	if _, err := h.db.Reports().InsertOne(context.TODO(), report); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to submit report"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"message": "Report submitted. Our team will review it."})
}

func (h *ReportHandler) ListReports(c *gin.Context) {
	status := strings.ToLower(strings.TrimSpace(c.DefaultQuery("status", "pending")))
	filter := bson.M{}
	switch status {
	case "pending":
		filter = bson.M{"$or": []bson.M{
			{"status": "pending"},
			{"status": bson.M{"$exists": false}},
		}}
	case "resolved", "dismissed":
		filter["status"] = status
	case "all":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "status must be pending, resolved, dismissed, or all"})
		return
	}

	cursor, err := h.db.Reports().Find(
		c.Request.Context(),
		filter,
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(100),
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch reports"})
		return
	}
	defer cursor.Close(c.Request.Context())

	var reports []models.Report
	if err := cursor.All(c.Request.Context(), &reports); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to decode reports"})
		return
	}

	results := make([]adminReport, 0, len(reports))
	for _, report := range reports {
		result := adminReport{Report: report, TargetContent: "Target is no longer available"}
		var reporter models.User
		if err := h.db.Users().FindOne(c.Request.Context(), bson.M{"_id": report.ReporterID}).Decode(&reporter); err == nil {
			result.ReporterUsername = reporter.Username
		} else if !errors.Is(err, mongo.ErrNoDocuments) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load report reporter"})
			return
		}

		switch report.TargetType {
		case "artwork":
			var artwork models.Artwork
			err := h.db.Artworks().FindOne(c.Request.Context(), bson.M{"_id": report.TargetID}).Decode(&artwork)
			if err == nil {
				result.TargetContent = artwork.Title
				result.TargetURL = "/artwork/" + artwork.ID.Hex()
			} else if !errors.Is(err, mongo.ErrNoDocuments) {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load reported artwork"})
				return
			}
		case "comment":
			var comment models.Comment
			err := h.db.Comments().FindOne(c.Request.Context(), bson.M{"_id": report.TargetID}).Decode(&comment)
			if err == nil {
				result.TargetContent = comment.Text
				result.TargetURL = "/artwork/" + comment.ArtworkID.Hex()
			} else if !errors.Is(err, mongo.ErrNoDocuments) {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load reported comment"})
				return
			}
		case "user":
			var user models.User
			err := h.db.Users().FindOne(c.Request.Context(), bson.M{"_id": report.TargetID}).Decode(&user)
			if err == nil {
				result.TargetContent = "@" + user.Username
				result.TargetURL = "/profile/" + user.Username
			} else if !errors.Is(err, mongo.ErrNoDocuments) {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load reported user"})
				return
			}
		}
		results = append(results, result)
	}

	c.JSON(http.StatusOK, gin.H{"reports": results})
}

func (h *ReportHandler) ReviewReport(c *gin.Context) {
	reportID, err := primitive.ObjectIDFromHex(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid report ID"})
		return
	}
	userID, exists := c.Get("userID")
	reviewerID, ok := userID.(primitive.ObjectID)
	if !exists || !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "User not authenticated"})
		return
	}

	var req struct {
		Status     string `json:"status" binding:"required"`
		Action     string `json:"action"`
		ReviewNote string `json:"reviewNote"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	req.Status = strings.ToLower(strings.TrimSpace(req.Status))
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	req.ReviewNote = strings.TrimSpace(req.ReviewNote)

	var report models.Report
	if err := h.db.Reports().FindOne(c.Request.Context(), bson.M{"_id": reportID}).Decode(&report); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Report not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load report"})
		return
	}
	if err := validateReviewRequest(report.TargetType, req.Status, req.Action, req.ReviewNote); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if report.Status != "" && report.Status != "pending" {
		c.JSON(http.StatusConflict, gin.H{"error": "Report has already been reviewed"})
		return
	}

	if req.Status == "resolved" {
		if err := h.applyReportAction(c.Request.Context(), report, req.Action); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to apply moderation action"})
			return
		}
	}

	now := time.Now()
	result, err := h.db.Reports().UpdateOne(c.Request.Context(), bson.M{
		"_id": reportID,
		"$or": []bson.M{
			{"status": "pending"},
			{"status": bson.M{"$exists": false}},
		},
	}, bson.M{"$set": bson.M{
		"status":     req.Status,
		"action":     req.Action,
		"reviewNote": req.ReviewNote,
		"reviewedBy": reviewerID,
		"reviewedAt": now,
	}})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save report review"})
		return
	}
	if result.MatchedCount == 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "Report has already been reviewed"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Report review saved"})
}

func validateReviewRequest(targetType, status, action, reviewNote string) error {
	if status != "resolved" && status != "dismissed" {
		return fmt.Errorf("status must be resolved or dismissed")
	}
	if len(reviewNote) > maxReviewNoteLength {
		return fmt.Errorf("reviewNote must be %d characters or fewer", maxReviewNoteLength)
	}
	switch action {
	case "", "none":
	case "hide_artwork":
		if status != "resolved" || targetType != "artwork" {
			return fmt.Errorf("hide_artwork is only valid for resolved artwork reports")
		}
	case "delete_comment":
		if status != "resolved" || targetType != "comment" {
			return fmt.Errorf("delete_comment is only valid for resolved comment reports")
		}
	default:
		return fmt.Errorf("action must be none, hide_artwork, or delete_comment")
	}
	return nil
}

func (h *ReportHandler) applyReportAction(ctx context.Context, report models.Report, action string) error {
	switch action {
	case "", "none":
		return nil
	case "hide_artwork":
		result, err := h.db.Artworks().UpdateOne(ctx, bson.M{"_id": report.TargetID}, bson.M{
			"$set": bson.M{"isPublic": false, "updatedAt": time.Now()},
		})
		if err != nil {
			return err
		}
		if result.MatchedCount == 0 {
			return fmt.Errorf("reported artwork not found")
		}
	case "delete_comment":
		var comment models.Comment
		err := h.db.Comments().FindOne(ctx, bson.M{"_id": report.TargetID}).Decode(&comment)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil
		}
		if err != nil {
			return err
		}

		cursor, err := h.db.Comments().Find(ctx, bson.M{"artworkId": comment.ArtworkID})
		if err != nil {
			return err
		}
		defer cursor.Close(ctx)
		var comments []models.Comment
		if err := cursor.All(ctx, &comments); err != nil {
			return err
		}
		commentIDs := append([]primitive.ObjectID{comment.ID}, collectCommentDescendants(comments, comment.ID)...)
		deleted, err := h.db.Comments().DeleteMany(ctx, bson.M{"_id": bson.M{"$in": commentIDs}})
		if err != nil {
			return err
		}
		if _, err := h.db.CommentLikes().DeleteMany(ctx, bson.M{"commentId": bson.M{"$in": commentIDs}}); err != nil {
			return err
		}
		if deleted.DeletedCount > 0 {
			if _, err := h.db.Artworks().UpdateOne(ctx, bson.M{"_id": comment.ArtworkID}, bson.M{
				"$inc": bson.M{"metrics.comments": -deleted.DeletedCount},
			}); err != nil {
				return err
			}
		}
	}
	return nil
}
