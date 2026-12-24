package handlers

import (
	"strings"
	"testing"
	"time"

	"generative-art-marketplace/internal/models"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestValidateOfferAmount(t *testing.T) {
	tests := []struct {
		name             string
		amount           float64
		askingPrice      float64
		allowAskingPrice bool
		wantErr          bool
	}{
		{name: "below asking price", amount: 80, askingPrice: 100},
		{name: "equal initial offer rejected", amount: 100, askingPrice: 100, wantErr: true},
		{name: "equal counter accepted", amount: 100, askingPrice: 100, allowAskingPrice: true},
		{name: "counter above asking rejected", amount: 100.01, askingPrice: 100, allowAskingPrice: true, wantErr: true},
		{name: "zero rejected", amount: 0, askingPrice: 100, wantErr: true},
		{name: "invalid asking price rejected", amount: 1, askingPrice: 0, wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateOfferAmount(test.amount, test.askingPrice, test.allowAskingPrice)
			if (err != nil) != test.wantErr {
				t.Fatalf("validateOfferAmount() error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}

func TestNormalizeOfferMessage(t *testing.T) {
	message, err := normalizeOfferMessage("  Interested in this piece  ")
	if err != nil {
		t.Fatalf("normalizeOfferMessage() error = %v", err)
	}
	if message != "Interested in this piece" {
		t.Fatalf("normalizeOfferMessage() = %q", message)
	}

	if _, err := normalizeOfferMessage(strings.Repeat("é", 501)); err == nil {
		t.Fatal("normalizeOfferMessage() accepted a message longer than 500 characters")
	}
}

func TestOfferExpired(t *testing.T) {
	now := time.Now()
	if !offerExpired(models.Offer{ExpiresAt: now}, now) {
		t.Fatal("offer expiring at the current time should be expired")
	}
	if offerExpired(models.Offer{ExpiresAt: now.Add(time.Second)}, now) {
		t.Fatal("offer expiring in the future should remain active")
	}
}

func TestTransitionOffer(t *testing.T) {
	buyerID := primitive.NewObjectID()
	sellerID := primitive.NewObjectID()
	outsiderID := primitive.NewObjectID()
	offer := models.Offer{
		BuyerID:       buyerID,
		SellerID:      sellerID,
		Amount:        75,
		CounterAmount: 90,
		Status:        offerStatusPending,
	}

	status, amount, err := transitionOffer(offer, sellerID, "accept")
	if err != nil || status != offerStatusAccepted || amount != offer.Amount {
		t.Fatalf("seller accept = (%q, %v, %v), want accepted for %v", status, amount, err, offer.Amount)
	}

	if _, _, err := transitionOffer(offer, buyerID, "accept"); err == nil {
		t.Fatal("buyer accepted an initial offer")
	}
	if _, _, err := transitionOffer(offer, outsiderID, "withdraw"); err == nil {
		t.Fatal("unrelated user changed an offer")
	}

	offer.Status = offerStatusCountered
	status, amount, err = transitionOffer(offer, buyerID, "accept_counter")
	if err != nil || status != offerStatusAccepted || amount != offer.CounterAmount {
		t.Fatalf("buyer accept counter = (%q, %v, %v), want accepted for %v", status, amount, err, offer.CounterAmount)
	}

	status, _, err = transitionOffer(offer, buyerID, "withdraw")
	if err != nil || status != offerStatusWithdrawn {
		t.Fatalf("buyer withdraw = (%q, %v), want withdrawn", status, err)
	}
}
