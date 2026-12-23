// This file defines the NutritionCommunityRepository interface and its GORM-backed implementation for
// Part 2 Q2/Q4 community features: user feedback events, recipe reviews with moderation, rating
// recomputation, and the quality-control moderation queue. All user-scoped methods filter by user_id.
package repositories

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"nutrysync/go-api/models"
)

const (
	defaultCommunityFeedbackLimit = 25
	maximumCommunityFeedbackLimit = 100
)

// NutritionCommunityEntityReview is the canonical "review" entity type for moderation requests.
const NutritionCommunityEntityReview = "review"

// NutritionCommunityEntityRecipe is the canonical "recipe" entity type for moderation requests.
const NutritionCommunityEntityRecipe = "recipe"

// NutritionCommunityActionApprove is the canonical "approve" moderation action.
const NutritionCommunityActionApprove = "approve"

// NutritionCommunityActionReject is the canonical "reject" moderation action.
const NutritionCommunityActionReject = "reject"

// ErrNutritionCommunityEntityNotFound is returned when a moderation target does not exist.
var ErrNutritionCommunityEntityNotFound = errors.New("nutrition community entity not found")

// ModerationQueuePayload pairs the pending reviews and pending/unverified custom recipes awaiting review.
type ModerationQueuePayload struct {
	PendingReviews []models.RecipeReview `json:"pendingReviews"`
	PendingRecipes []models.Recipe       `json:"pendingRecipes"`
}

// NutritionCommunityRepository defines user-scoped feedback, review, rating, and moderation operations.
type NutritionCommunityRepository interface {
	RecordNutritionFeedbackEvent(ctx context.Context, event *models.NutritionFeedbackEvent) (*models.NutritionFeedbackEvent, error)
	ListRecentNutritionFeedbackEvents(ctx context.Context, userID string, limit int) ([]models.NutritionFeedbackEvent, error)
	UpsertRecipeReview(ctx context.Context, review *models.RecipeReview) (*models.RecipeReview, error)
	ListRecipeReviewsForViewer(ctx context.Context, recipeID string, userID string) ([]models.RecipeReview, error)
	ComputeAndUpdateRecipeRating(ctx context.Context, recipeID string) (*models.Recipe, error)
	ListModerationQueue(ctx context.Context) (*ModerationQueuePayload, error)
	ModerateEntity(ctx context.Context, entityType string, entityID string, action string, verify bool) error
}

// GormNutritionCommunityRepository implements NutritionCommunityRepository using a GORM *gorm.DB connection.
type GormNutritionCommunityRepository struct {
	databaseConnection *gorm.DB
}

// NewGormNutritionCommunityRepository constructs a GormNutritionCommunityRepository after verifying the connection.
func NewGormNutritionCommunityRepository(databaseConnection *gorm.DB) (*GormNutritionCommunityRepository, error) {
	if databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	return &GormNutritionCommunityRepository{databaseConnection: databaseConnection}, nil
}

// RecordNutritionFeedbackEvent inserts a validated user feedback event with an auto-generated CreatedAt.
func (repository *GormNutritionCommunityRepository) RecordNutritionFeedbackEvent(
	ctx context.Context,
	event *models.NutritionFeedbackEvent,
) (*models.NutritionFeedbackEvent, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if event == nil {
		return nil, errors.New("nutrition feedback event must not be nil")
	}
	trimmedUserID := strings.TrimSpace(event.UserID)
	if trimmedUserID == "" {
		return nil, errors.New("nutrition feedback event user ID must not be empty")
	}
	event.UserID = trimmedUserID
	event.EventType = strings.ToLower(strings.TrimSpace(event.EventType))
	if !models.IsCanonicalNutritionFeedbackEventType(event.EventType) {
		return nil, errors.New("unsupported nutrition feedback event type")
	}
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now().UTC()
	}
	if createError := repository.databaseConnection.WithContext(ctx).Create(event).Error; createError != nil {
		return nil, createError
	}
	return event, nil
}

// ListRecentNutritionFeedbackEvents returns the user's most recent feedback events (newest first), up to limit.
func (repository *GormNutritionCommunityRepository) ListRecentNutritionFeedbackEvents(
	ctx context.Context,
	userID string,
	limit int,
) ([]models.NutritionFeedbackEvent, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}
	var events []models.NutritionFeedbackEvent
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("user_id = ?", strings.TrimSpace(userID)).
		Order("created_at DESC").
		Limit(resolveCommunityListLimit(limit)).
		Find(&events)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}
	if events == nil {
		events = []models.NutritionFeedbackEvent{}
	}
	return events, nil
}

// UpsertRecipeReview creates or updates the user's review for a recipe, preserving the original CreatedAt on update.
func (repository *GormNutritionCommunityRepository) UpsertRecipeReview(
	ctx context.Context,
	review *models.RecipeReview,
) (*models.RecipeReview, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if review == nil {
		return nil, errors.New("recipe review must not be nil")
	}
	trimmedRecipeID := strings.TrimSpace(review.RecipeID)
	if trimmedRecipeID == "" {
		return nil, errors.New("recipe review recipe ID must not be empty")
	}
	trimmedUserID := strings.TrimSpace(review.UserID)
	if trimmedUserID == "" {
		return nil, errors.New("recipe review user ID must not be empty")
	}
	if review.Rating < 1 || review.Rating > 5 {
		return nil, errors.New("recipe review rating must be between 1 and 5")
	}
	review.RecipeID = trimmedRecipeID
	review.UserID = trimmedUserID

	transactionError := repository.databaseConnection.WithContext(ctx).Transaction(func(transactionDB *gorm.DB) error {
		var existingReview models.RecipeReview
		lookupResult := transactionDB.
			Where("recipe_id = ? AND user_id = ?", trimmedRecipeID, trimmedUserID).
			First(&existingReview)
		if lookupResult.Error != nil && !errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) {
			return lookupResult.Error
		}

		nowUTC := time.Now().UTC()
		if errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) || strings.TrimSpace(existingReview.ID) == "" {
			if review.CreatedAt.IsZero() {
				review.CreatedAt = nowUTC
			}
			review.UpdatedAt = nowUTC
			return transactionDB.Create(review).Error
		}

		review.ID = existingReview.ID
		review.CreatedAt = existingReview.CreatedAt
		review.UpdatedAt = nowUTC
		return transactionDB.Model(&existingReview).Updates(map[string]interface{}{
			"rating":            review.Rating,
			"comment":           review.Comment,
			"moderation_status": review.ModerationStatus,
			"updated_at":        review.UpdatedAt,
		}).Error
	})
	if transactionError != nil {
		return nil, transactionError
	}
	return review, nil
}

// ListRecipeReviewsForViewer returns approved reviews plus the authenticated user's own review for a recipe.
func (repository *GormNutritionCommunityRepository) ListRecipeReviewsForViewer(
	ctx context.Context,
	recipeID string,
	userID string,
) ([]models.RecipeReview, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(recipeID, "recipe ID"); validationError != nil {
		return nil, validationError
	}
	if validationError := validateNonBlankRepositoryValue(userID, "user ID"); validationError != nil {
		return nil, validationError
	}
	var reviews []models.RecipeReview
	queryResult := repository.databaseConnection.WithContext(ctx).
		Where("recipe_id = ?", strings.TrimSpace(recipeID)).
		Where("moderation_status = ? OR user_id = ?", models.RecipeReviewModerationStatusApproved, strings.TrimSpace(userID)).
		Order("created_at DESC").
		Find(&reviews)
	if queryResult.Error != nil {
		return nil, queryResult.Error
	}
	if reviews == nil {
		reviews = []models.RecipeReview{}
	}
	return reviews, nil
}

// recipeReviewAggregate holds the approved review count and average rating for a single recipe.
type recipeReviewAggregate struct {
	Count   int     `gorm:"column:count"`
	Average float64 `gorm:"column:average"`
}

// ComputeAndUpdateRecipeRating recomputes a recipe's AverageRating and ReviewCount from its approved reviews
// and persists the result, returning the updated recipe.
func (repository *GormNutritionCommunityRepository) ComputeAndUpdateRecipeRating(
	ctx context.Context,
	recipeID string,
) (*models.Recipe, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(recipeID, "recipe ID"); validationError != nil {
		return nil, validationError
	}

	var aggregate recipeReviewAggregate
	if aggregateError := repository.databaseConnection.WithContext(ctx).
		Model(&models.RecipeReview{}).
		Select("COUNT(*) AS count, COALESCE(AVG(rating), 0) AS average").
		Where("recipe_id = ? AND moderation_status = ?", strings.TrimSpace(recipeID), models.RecipeReviewModerationStatusApproved).
		Scan(&aggregate).Error; aggregateError != nil {
		return nil, aggregateError
	}

	if updateError := repository.databaseConnection.WithContext(ctx).
		Model(&models.Recipe{}).
		Where("id = ?", strings.TrimSpace(recipeID)).
		Updates(map[string]interface{}{
			"average_rating": aggregate.Average,
			"review_count":   aggregate.Count,
		}).Error; updateError != nil {
		return nil, updateError
	}

	var recipeRecord models.Recipe
	reloadResult := repository.databaseConnection.WithContext(ctx).First(&recipeRecord, "id = ?", strings.TrimSpace(recipeID))
	if reloadResult.Error != nil {
		if errors.Is(reloadResult.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, reloadResult.Error
	}
	return &recipeRecord, nil
}

// ListModerationQueue returns pending reviews and pending/unverified custom recipes for quality-control review.
func (repository *GormNutritionCommunityRepository) ListModerationQueue(
	ctx context.Context,
) (*ModerationQueuePayload, error) {
	if repository == nil || repository.databaseConnection == nil {
		return nil, errors.New("database connection must not be nil")
	}

	var pendingReviews []models.RecipeReview
	if reviewError := repository.databaseConnection.WithContext(ctx).
		Where("moderation_status = ?", models.RecipeReviewModerationStatusPending).
		Order("created_at ASC").
		Find(&pendingReviews).Error; reviewError != nil {
		return nil, reviewError
	}

	var pendingRecipes []models.Recipe
	if recipeError := repository.databaseConnection.WithContext(ctx).
		Where("owner_user_id IS NOT NULL").
		Where("moderation_status = ? OR is_verified = ?", models.RecipeModerationStatusPending, false).
		Order("created_at ASC").
		Find(&pendingRecipes).Error; recipeError != nil {
		return nil, recipeError
	}

	return &ModerationQueuePayload{
		PendingReviews: nonNilRecipeReviews(pendingReviews),
		PendingRecipes: nonNilRecipes(pendingRecipes),
	}, nil
}

// ModerateEntity applies an approve/reject action to a review or recipe, optionally verifying a recipe,
// and recomputes the recipe rating whenever a review's moderation status changes.
func (repository *GormNutritionCommunityRepository) ModerateEntity(
	ctx context.Context,
	entityType string,
	entityID string,
	action string,
	verify bool,
) error {
	if repository == nil || repository.databaseConnection == nil {
		return errors.New("database connection must not be nil")
	}
	if validationError := validateNonBlankRepositoryValue(entityID, "entity ID"); validationError != nil {
		return validationError
	}
	normalizedAction := strings.ToLower(strings.TrimSpace(action))
	if normalizedAction != NutritionCommunityActionApprove && normalizedAction != NutritionCommunityActionReject {
		return errors.New("moderation action must be approve or reject")
	}

	switch strings.ToLower(strings.TrimSpace(entityType)) {
	case NutritionCommunityEntityReview:
		return repository.moderateReview(ctx, entityID, normalizedAction)
	case NutritionCommunityEntityRecipe:
		return repository.moderateRecipe(ctx, entityID, normalizedAction, verify)
	default:
		return errors.New("moderation entity type must be review or recipe")
	}
}

// moderateReview updates a review's moderation status and recomputes the parent recipe's rating.
func (repository *GormNutritionCommunityRepository) moderateReview(
	ctx context.Context,
	entityID string,
	action string,
) error {
	var reviewRecord models.RecipeReview
	lookupResult := repository.databaseConnection.WithContext(ctx).First(&reviewRecord, "id = ?", entityID)
	if lookupResult.Error != nil {
		if errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) {
			return ErrNutritionCommunityEntityNotFound
		}
		return lookupResult.Error
	}

	resolvedStatus := models.RecipeReviewModerationStatusRejected
	if action == NutritionCommunityActionApprove {
		resolvedStatus = models.RecipeReviewModerationStatusApproved
	}
	if updateError := repository.databaseConnection.WithContext(ctx).
		Model(&models.RecipeReview{}).
		Where("id = ?", entityID).
		Updates(map[string]interface{}{
			"moderation_status": resolvedStatus,
			"updated_at":        time.Now().UTC(),
		}).Error; updateError != nil {
		return updateError
	}

	_, ratingError := repository.ComputeAndUpdateRecipeRating(ctx, reviewRecord.RecipeID)
	return ratingError
}

// moderateRecipe updates a recipe's moderation status and optional verified flag.
func (repository *GormNutritionCommunityRepository) moderateRecipe(
	ctx context.Context,
	entityID string,
	action string,
	verify bool,
) error {
	var recipeRecord models.Recipe
	lookupResult := repository.databaseConnection.WithContext(ctx).First(&recipeRecord, "id = ?", entityID)
	if lookupResult.Error != nil {
		if errors.Is(lookupResult.Error, gorm.ErrRecordNotFound) {
			return ErrNutritionCommunityEntityNotFound
		}
		return lookupResult.Error
	}

	updates := map[string]interface{}{}
	if action == NutritionCommunityActionApprove {
		updates["moderation_status"] = models.RecipeModerationStatusApproved
		if verify {
			updates["is_verified"] = true
		}
	} else {
		updates["moderation_status"] = models.RecipeModerationStatusRejected
		updates["is_verified"] = false
	}

	return repository.databaseConnection.WithContext(ctx).
		Model(&models.Recipe{}).
		Where("id = ?", entityID).
		Updates(updates).Error
}

// resolveCommunityListLimit clamps the requested limit to the inclusive range [1, maximumCommunityFeedbackLimit].
func resolveCommunityListLimit(limit int) int {
	if limit <= 0 {
		return defaultCommunityFeedbackLimit
	}
	if limit > maximumCommunityFeedbackLimit {
		return maximumCommunityFeedbackLimit
	}
	return limit
}

// nonNilRecipeReviews ensures a non-nil review slice.
func nonNilRecipeReviews(reviews []models.RecipeReview) []models.RecipeReview {
	if reviews == nil {
		return []models.RecipeReview{}
	}
	return reviews
}

// nonNilRecipes ensures a non-nil recipe slice.
func nonNilRecipes(recipes []models.Recipe) []models.Recipe {
	if recipes == nil {
		return []models.Recipe{}
	}
	return recipes
}
