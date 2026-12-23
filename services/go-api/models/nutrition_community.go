// This file defines the Part 2 community quality models:
// NutritionFeedbackEvent (user preference/feedback history) and RecipeReview
// (community ratings & reviews with moderation status), plus the canonical
// event-type and moderation-status enums shared by the repositories and handlers.
package models

import (
	"strings"
	"time"
)

// Canonical nutrition feedback event types recorded for Q2 preference history.
const (
	NutritionFeedbackEventTypeSwap              = "swap"
	NutritionFeedbackEventTypeSelectAlternative = "select_alternative"
	NutritionFeedbackEventTypeRegenerate        = "regenerate"
	NutritionFeedbackEventTypeSubstitute        = "substitute"
	NutritionFeedbackEventTypeRate              = "rate"
)

// Canonical RecipeReview moderation statuses.
const (
	RecipeReviewModerationStatusPending  = "pending"
	RecipeReviewModerationStatusApproved = "approved"
	RecipeReviewModerationStatusRejected = "rejected"
)

// Canonical Recipe moderation statuses.
const (
	RecipeModerationStatusPending  = "pending"
	RecipeModerationStatusApproved = "approved"
	RecipeModerationStatusRejected = "rejected"
)

// canonicalNutritionFeedbackEventTypes is the closed set of accepted feedback event types.
var canonicalNutritionFeedbackEventTypes = map[string]struct{}{
	NutritionFeedbackEventTypeSwap:              {},
	NutritionFeedbackEventTypeSelectAlternative: {},
	NutritionFeedbackEventTypeRegenerate:        {},
	NutritionFeedbackEventTypeSubstitute:        {},
	NutritionFeedbackEventTypeRate:              {},
}

// IsCanonicalNutritionFeedbackEventType reports whether candidateType is a supported feedback event type.
func IsCanonicalNutritionFeedbackEventType(candidateType string) bool {
	_, exists := canonicalNutritionFeedbackEventTypes[strings.ToLower(strings.TrimSpace(candidateType))]
	return exists
}

// IsCanonicalRecipeReviewModerationStatus reports whether candidateStatus is a supported review moderation status.
func IsCanonicalRecipeReviewModerationStatus(candidateStatus string) bool {
	switch strings.ToLower(strings.TrimSpace(candidateStatus)) {
	case RecipeReviewModerationStatusPending, RecipeReviewModerationStatusApproved, RecipeReviewModerationStatusRejected:
		return true
	default:
		return false
	}
}

// IsCanonicalRecipeModerationStatus reports whether candidateStatus is a supported recipe moderation status.
func IsCanonicalRecipeModerationStatus(candidateStatus string) bool {
	switch strings.ToLower(strings.TrimSpace(candidateStatus)) {
	case RecipeModerationStatusPending, RecipeModerationStatusApproved, RecipeModerationStatusRejected:
		return true
	default:
		return false
	}
}

// NutritionFeedbackEvent records a single user preference/feedback signal (swap, select-alternative,
// regenerate, substitute, or rate) used to build the compact PII-free preference history summary.
type NutritionFeedbackEvent struct {
	ID        string    `gorm:"type:uuid;default:gen_random_uuid();primaryKey" json:"id"`
	UserID    string    `gorm:"column:user_id;type:uuid;index;not null" json:"userId"`
	User      User      `gorm:"foreignKey:UserID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
	EventType string    `gorm:"column:event_type;size:32;not null" json:"eventType"`
	EntityID  string    `gorm:"column:entity_id;size:64" json:"entityId"`
	Summary   string    `gorm:"column:summary;type:text" json:"summary"`
	CreatedAt time.Time `gorm:"column:created_at;autoCreateTime" json:"createdAt"`
}

// TableName specifies the PostgreSQL table name for NutritionFeedbackEvent records.
func (NutritionFeedbackEvent) TableName() string {
	return "nutrition_feedback_events"
}

// RecipeReview stores a user's 1..5 rating and optional comment for a recipe, with a moderation
// status (pending|approved|rejected) that gates whether it is visible to other viewers.
type RecipeReview struct {
	ID               string    `gorm:"type:uuid;default:gen_random_uuid();primaryKey" json:"id"`
	RecipeID         string    `gorm:"column:recipe_id;size:64;index;not null" json:"recipeId"`
	UserID           string    `gorm:"column:user_id;type:uuid;index;not null" json:"userId"`
	User             User      `gorm:"foreignKey:UserID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
	Rating           int       `gorm:"column:rating;not null" json:"rating"`
	Comment          string    `gorm:"column:comment;type:text" json:"comment"`
	ModerationStatus string    `gorm:"column:moderation_status;size:24;default:'pending';not null" json:"moderationStatus"`
	CreatedAt        time.Time `gorm:"column:created_at;autoCreateTime" json:"createdAt"`
	UpdatedAt        time.Time `gorm:"column:updated_at;autoUpdateTime" json:"updatedAt"`
}

// TableName specifies the PostgreSQL table name for RecipeReview records.
func (RecipeReview) TableName() string {
	return "recipe_reviews"
}
