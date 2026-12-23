// Package main is the entry point for the Go API authentication and health check HTTP server running on port 8080.
package main

import (
	"bufio"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strings"
	_ "time/tzdata"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/github"
	"nutrysync/go-api/auth"
	"nutrysync/go-api/database"
	"nutrysync/go-api/handlers"
	"nutrysync/go-api/middleware"
	"nutrysync/go-api/nutrition"
	"nutrysync/go-api/repositories"
	"nutrysync/go-api/security"
)

// LoadDotEnvFileIfPresent reads one or more .env files (if present), ignores blank lines and '#' comments,
// parses KEY=VALUE pairs (stripping optional surrounding quotes), and populates os.Setenv only when os.Getenv(key) is currently empty.
func LoadDotEnvFileIfPresent(filePaths ...string) {
	for _, rawFilePath := range filePaths {
		trimmedFilePath := strings.TrimSpace(rawFilePath)
		if trimmedFilePath == "" {
			continue
		}

		envFile, openError := os.Open(trimmedFilePath)
		if openError != nil {
			continue
		}

		scanner := bufio.NewScanner(envFile)
		for scanner.Scan() {
			trimmedLine := strings.TrimSpace(scanner.Text())
			if trimmedLine == "" || strings.HasPrefix(trimmedLine, "#") {
				continue
			}

			trimmedLine = strings.TrimSpace(strings.TrimPrefix(trimmedLine, "export "))
			separatorIndex := strings.Index(trimmedLine, "=")
			if separatorIndex <= 0 {
				continue
			}

			key := strings.TrimSpace(trimmedLine[:separatorIndex])
			value := strings.TrimSpace(trimmedLine[separatorIndex+1:])
			if key == "" {
				continue
			}

			if len(value) >= 2 {
				if (strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`)) ||
					(strings.HasPrefix(value, `'`) && strings.HasSuffix(value, `'`)) {
					value = value[1 : len(value)-1]
				}
			}

			if strings.TrimSpace(os.Getenv(key)) == "" {
				_ = os.Setenv(key, value)
			}
		}
		_ = scanner.Err()

		_ = envFile.Close()
	}
}

// handleServiceHealthCheck writes the JSON health check status response for GET /health.
func handleServiceHealthCheck(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	healthCheckResponse := handlers.ServiceHealthCheckResponse{
		Status:  "ok",
		Service: "go-api",
	}

	_ = json.NewEncoder(w).Encode(healthCheckResponse)
}

// CreateApplicationMux builds and returns an *http.ServeMux with the health check route
// and optional user registration, session/authentication, Google OAuth, and GitHub OAuth routes registered.
func CreateApplicationMux(
	userRegistrationHandler *handlers.UserRegistrationHandler,
	userSessionHandler *handlers.UserSessionHandler,
	oauthHandlers ...any,
) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", handleServiceHealthCheck)

	if userRegistrationHandler != nil {
		mux.HandleFunc("POST /api/auth/register", userRegistrationHandler.HandleUserRegistrationRequest)
		mux.HandleFunc("GET /api/auth/verify", userRegistrationHandler.HandleUserEmailVerificationRequest)
	}

	if userSessionHandler != nil {
		mux.HandleFunc("POST /api/auth/login", userSessionHandler.HandleUserLoginRequest)
		mux.HandleFunc("POST /api/auth/refresh", userSessionHandler.HandleRefreshTokenRotationRequest)
		mux.HandleFunc("POST /api/auth/logout", userSessionHandler.HandleUserLogoutRequest)
		mux.HandleFunc("GET /api/auth/session", userSessionHandler.HandleVerifyActiveSessionRequest)
		mux.HandleFunc("POST /api/auth/consent", userSessionHandler.HandleUserGDPRConsentRequest)
		mux.HandleFunc("DELETE /api/auth/account", userSessionHandler.HandleDeleteAuthenticatedUserAccountRequest)
	}

	for _, candidateHandler := range oauthHandlers {
		switch typedHandler := candidateHandler.(type) {
		case *handlers.GoogleOAuthHandler:
			if typedHandler != nil {
				mux.HandleFunc("GET /api/auth/oauth/google", typedHandler.HandleGoogleOAuthLogin)
				mux.HandleFunc("GET /api/auth/oauth/google/callback", typedHandler.HandleGoogleOAuthCallback)
			}
		case *handlers.GitHubOAuthHandler:
			if typedHandler != nil {
				mux.HandleFunc("GET /api/auth/oauth/github", typedHandler.HandleGitHubOAuthLogin)
				mux.HandleFunc("GET /api/auth/oauth/github/callback", typedHandler.HandleGitHubOAuthCallback)
			}
		case *handlers.TwoFactorHandler:
			if typedHandler != nil {
				mux.HandleFunc("POST /api/auth/2fa/setup", typedHandler.HandleTwoFactorSetupRequest)
				mux.HandleFunc("POST /api/auth/2fa/enable", typedHandler.HandleTwoFactorEnableRequest)
				mux.HandleFunc("POST /api/auth/2fa/disable", typedHandler.HandleTwoFactorDisableRequest)
				mux.HandleFunc("POST /api/auth/2fa/login-verify", typedHandler.HandleTwoFactorLoginVerifyRequest)
			}
		case *handlers.PasswordResetHandler:
			if typedHandler != nil {
				mux.HandleFunc("POST /api/auth/passwordreset", typedHandler.HandleRequestPasswordReset)
				mux.HandleFunc("POST /api/auth/passwordreset/confirm", typedHandler.HandleConfirmPasswordReset)
			}
		case *handlers.HealthProfileHandler:
			if typedHandler != nil {
				mux.HandleFunc("GET /api/health/profile", typedHandler.HandleGetHealthProfile)
				mux.HandleFunc("POST /api/health/profile", typedHandler.HandleSaveHealthProfile)
				mux.HandleFunc("PUT /api/health/profile", typedHandler.HandleSaveHealthProfile)
				mux.HandleFunc("GET /api/health/weight", typedHandler.HandleListWeightEntries)
				mux.HandleFunc("POST /api/health/weight", typedHandler.HandleLogWeightEntry)
				mux.HandleFunc("PUT /api/health/weight/{id}", typedHandler.HandleUpdateWeightEntry)
				mux.HandleFunc("DELETE /api/health/weight/{id}", typedHandler.HandleDeleteWeightEntry)
				mux.HandleFunc("GET /api/health/activity", typedHandler.HandleListActivityEntries)
				mux.HandleFunc("POST /api/health/activity", typedHandler.HandleLogActivityEntry)
				mux.HandleFunc("PUT /api/health/activity/{id}", typedHandler.HandleUpdateActivityEntry)
				mux.HandleFunc("DELETE /api/health/activity/{id}", typedHandler.HandleDeleteActivityEntry)
				mux.HandleFunc("GET /api/health/export", typedHandler.HandleExportUserHealthData)
				mux.HandleFunc("GET /api/health/dashboard", typedHandler.HandleGetHealthDashboard)
				mux.HandleFunc("POST /api/health/insights/regenerate", typedHandler.HandleRegenerateAIInsights)
			}
		case *handlers.NutritionPreferenceHandler:
			if typedHandler != nil {
				mux.HandleFunc("GET /api/nutrition/preferences", typedHandler.HandleGetNutritionPreferences)
				mux.HandleFunc("PUT /api/nutrition/preferences", typedHandler.HandleSaveNutritionPreferences)
				mux.HandleFunc("POST /api/nutrition/preferences/suggest-defaults", typedHandler.HandleSuggestNutritionDefaults)
			}
		case *handlers.NutritionRecipeHandler:
			if typedHandler != nil {
				mux.HandleFunc("GET /api/nutrition/ingredients", typedHandler.HandleSearchIngredients)
				mux.HandleFunc("GET /api/nutrition/recipes", typedHandler.HandleSearchRecipes)
				mux.HandleFunc("GET /api/nutrition/recipes/{id}", typedHandler.HandleGetRecipeByID)
				mux.HandleFunc("POST /api/nutrition/recipes", typedHandler.HandleCreateCustomRecipe)
				mux.HandleFunc("POST /api/nutrition/recipes/generate", typedHandler.HandleGenerateCustomRecipe)
				mux.HandleFunc("POST /api/nutrition/recipes/{id}/substitute", typedHandler.HandleSubstituteRecipeIngredient)
				mux.HandleFunc("POST /api/nutrition/recipes/{id}/adjust-portions", typedHandler.HandleAdjustRecipePortions)
			}
		case *handlers.NutritionMealPlanHandler:
			if typedHandler != nil {
				mux.HandleFunc("GET /api/nutrition/meal-plans", typedHandler.HandleListMealPlans)
				mux.HandleFunc("POST /api/nutrition/meal-plans/generate", typedHandler.HandleGenerateMealPlan)
				mux.HandleFunc("GET /api/nutrition/meal-plans/{id}", typedHandler.HandleGetMealPlanByID)
				mux.HandleFunc("DELETE /api/nutrition/meal-plans/{id}", typedHandler.HandleDeleteMealPlan)
				mux.HandleFunc("POST /api/nutrition/meal-plans/{id}/regenerate", typedHandler.HandleRegenerateMealPlan)
				mux.HandleFunc("POST /api/nutrition/meal-plans/{id}/entries/{entryId}/regenerate", typedHandler.HandleRegenerateMealPlanEntry)
				mux.HandleFunc("POST /api/nutrition/meal-plans/{id}/entries/{entryId}/select-alternative", typedHandler.HandleSelectMealPlanAlternative)
				mux.HandleFunc("POST /api/nutrition/meal-plans/{id}/entries/swap", typedHandler.HandleSwapMealPlanEntries)
				mux.HandleFunc("POST /api/nutrition/meal-plans/{id}/entries", typedHandler.HandleAddManualMealPlanEntry)
				mux.HandleFunc("GET /api/nutrition/meal-plans/{id}/versions", typedHandler.HandleListMealPlanVersions)
				mux.HandleFunc("POST /api/nutrition/meal-plans/{id}/versions/{version}/restore", typedHandler.HandleRestoreMealPlanVersion)
			}
		case *handlers.NutritionShoppingListHandler:
			if typedHandler != nil {
				mux.HandleFunc("GET /api/nutrition/shopping-lists", typedHandler.HandleListShoppingLists)
				mux.HandleFunc("POST /api/nutrition/shopping-lists/generate", typedHandler.HandleGenerateShoppingList)
				mux.HandleFunc("GET /api/nutrition/shopping-lists/{id}", typedHandler.HandleGetShoppingList)
				mux.HandleFunc("PATCH /api/nutrition/shopping-lists/{id}", typedHandler.HandlePatchShoppingList)
				mux.HandleFunc("DELETE /api/nutrition/shopping-lists/{id}", typedHandler.HandleDeleteShoppingList)
			}
		case *handlers.NutritionAnalysisHandler:
			if typedHandler != nil {
				mux.HandleFunc("POST /api/nutrition/logs", typedHandler.HandleCreateNutritionLog)
				mux.HandleFunc("DELETE /api/nutrition/logs/{id}", typedHandler.HandleDeleteNutritionLog)
				mux.HandleFunc("GET /api/nutrition/analysis/daily", typedHandler.HandleGetDailyNutritionAnalysis)
				mux.HandleFunc("GET /api/nutrition/analysis/range", typedHandler.HandleGetRangeNutritionAnalysis)
				mux.HandleFunc("POST /api/nutrition/analysis/insights", typedHandler.HandleAnalyzeNutritionInsights)
			}
		case *handlers.NutritionCommunityHandler:
			if typedHandler != nil {
				mux.HandleFunc("GET /api/nutrition/feedback-history", typedHandler.HandleGetFeedbackHistory)
				mux.HandleFunc("GET /api/nutrition/recipes/{id}/reviews", typedHandler.HandleListRecipeReviews)
				mux.HandleFunc("POST /api/nutrition/recipes/{id}/reviews", typedHandler.HandleCreateRecipeReview)
				mux.HandleFunc("GET /api/nutrition/moderation/queue", typedHandler.HandleGetModerationQueue)
				mux.HandleFunc("POST /api/nutrition/moderation/{entityType}/{id}", typedHandler.HandleModerateEntity)
				mux.HandleFunc("GET /api/nutrition/analysis/micronutrients", typedHandler.HandleGetMicronutrientAnalysis)
			}
		}
	}

	return mux
}

func main() {
	LoadDotEnvFileIfPresent(".env", "../../.env")
	isProductionEnvironment := strings.EqualFold(strings.TrimSpace(os.Getenv("NODE_ENV")), "production") ||
		strings.EqualFold(strings.TrimSpace(os.Getenv("APP_ENV")), "production")
	if isProductionEnvironment {
		if _, encryptionKeyError := security.DataEncryptionKey(); encryptionKeyError != nil {
			log.Fatalf("Production requires a valid data encryption key: %v", encryptionKeyError)
		}
	}

	var userRegistrationHandler *handlers.UserRegistrationHandler
	var userSessionHandler *handlers.UserSessionHandler
	var googleOAuthHandler *handlers.GoogleOAuthHandler
	var githubOAuthHandler *handlers.GitHubOAuthHandler
	var twoFactorHandler *handlers.TwoFactorHandler
	var passwordResetHandler *handlers.PasswordResetHandler
	var healthProfileHandler *handlers.HealthProfileHandler
	var nutritionPreferenceHandler *handlers.NutritionPreferenceHandler
	var nutritionRecipeHandler *handlers.NutritionRecipeHandler
	var nutritionMealPlanHandler *handlers.NutritionMealPlanHandler
	var nutritionShoppingListHandler *handlers.NutritionShoppingListHandler
	var nutritionAnalysisHandler *handlers.NutritionAnalysisHandler
	var nutritionCommunityHandler *handlers.NutritionCommunityHandler

	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL != "" {
		databaseConnection, connectionError := database.ConnectToPostgreSQLDatabase(databaseURL)
		if connectionError != nil {
			log.Fatalf("Failed to connect to PostgreSQL database: %v", connectionError)
		}

		if migrationError := database.RunDatabaseMigrations(databaseConnection); migrationError != nil {
			log.Fatalf("Failed to run database migrations: %v", migrationError)
		}

		if seedError := database.SeedNutritionCatalogFromEmbeddedJSON(databaseConnection); seedError != nil {
			log.Fatalf("Failed to seed nutrition catalog: %v", seedError)
		}

		userRegistrationRepository := repositories.NewGormUserRegistrationRepository(databaseConnection)
		verificationEmailSender := auth.NewGmailSMTPVerificationEmailSender()
		userRegistrationHandler = handlers.NewUserRegistrationHandler(userRegistrationRepository, verificationEmailSender)

		userSessionRepository, sessionRepoError := repositories.NewGormUserSessionRepository(databaseConnection)
		if sessionRepoError != nil {
			log.Fatalf("Failed to initialize user session repository: %v", sessionRepoError)
		}

		jwtSecret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
		if jwtSecret == "" {
			jwtSecret = strings.TrimSpace(os.Getenv("ACCESS_TOKEN_SECRET"))
		}
		if jwtSecret == "" {
			jwtSecret = "development-fallback-jwt-secret"
		}

		isProduction := isProductionEnvironment

		initializedSessionHandler, sessionHandlerError := handlers.NewUserSessionHandler(
			userSessionRepository,
			jwtSecret,
			isProduction,
		)
		if sessionHandlerError != nil {
			log.Fatalf("Failed to initialize user session handler: %v", sessionHandlerError)
		}
		userSessionHandler = initializedSessionHandler

		accountRepository, accountRepoError := repositories.NewGormAccountRepository(databaseConnection)
		if accountRepoError != nil {
			log.Fatalf("Failed to initialize account repository: %v", accountRepoError)
		}

		appBaseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("APP_URL")), "/")
		if appBaseURL == "" {
			appBaseURL = "http://localhost:3000"
		}

		googleClientID := strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_ID"))
		if googleClientID == "" {
			googleClientID = strings.TrimSpace(os.Getenv("OAUTH_CLIENT_ID"))
		}

		googleClientSecret := strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_SECRET"))
		if googleClientSecret == "" {
			googleClientSecret = strings.TrimSpace(os.Getenv("OAUTH_CLIENT_SECRET"))
		}

		googleOAuthConfig := &oauth2.Config{
			ClientID:     googleClientID,
			ClientSecret: googleClientSecret,
			RedirectURL:  appBaseURL + "/api/auth/oauth/google/callback",
			Scopes:       []string{"openid", "email", "profile"},
			Endpoint: oauth2.Endpoint{
				AuthURL:   "https://accounts.google.com/o/oauth2/auth",
				TokenURL:  "https://oauth2.googleapis.com/token",
				AuthStyle: oauth2.AuthStyleInParams,
			},
		}

		initializedGoogleHandler, googleHandlerError := handlers.NewGoogleOAuthHandler(
			accountRepository,
			userSessionRepository,
			googleOAuthConfig,
			jwtSecret,
			appBaseURL,
			isProduction,
		)
		if googleHandlerError != nil {
			log.Fatalf("Failed to initialize Google OAuth handler: %v", googleHandlerError)
		}
		googleOAuthHandler = initializedGoogleHandler

		githubOAuthConfig := &oauth2.Config{
			ClientID:     strings.TrimSpace(os.Getenv("GITHUB_CLIENT_ID")),
			ClientSecret: strings.TrimSpace(os.Getenv("GITHUB_CLIENT_SECRET")),
			RedirectURL:  appBaseURL + "/api/auth/oauth/github/callback",
			Scopes:       []string{"read:user", "user:email"},
			Endpoint:     github.Endpoint,
		}

		initializedGitHubHandler, githubHandlerError := handlers.NewGitHubOAuthHandler(
			accountRepository,
			userSessionRepository,
			githubOAuthConfig,
			jwtSecret,
			appBaseURL,
			isProduction,
		)
		if githubHandlerError != nil {
			log.Fatalf("Failed to initialize GitHub OAuth handler: %v", githubHandlerError)
		}
		githubOAuthHandler = initializedGitHubHandler

		initializedTwoFactorHandler, twoFactorHandlerError := handlers.NewTwoFactorHandler(
			userSessionRepository,
			userSessionRepository,
			jwtSecret,
			isProduction,
		)
		if twoFactorHandlerError != nil {
			log.Fatalf("Failed to initialize two-factor handler: %v", twoFactorHandlerError)
		}
		twoFactorHandler = initializedTwoFactorHandler

		passwordResetRepository, passwordResetRepoError := repositories.NewGormPasswordResetRepository(databaseConnection)
		if passwordResetRepoError != nil {
			log.Fatalf("Failed to initialize password reset repository: %v", passwordResetRepoError)
		}

		passwordResetEmailSender := auth.NewGmailSMTPPasswordResetEmailSender()
		initializedPasswordResetHandler, passwordResetHandlerError := handlers.NewPasswordResetHandler(
			passwordResetRepository,
			passwordResetEmailSender,
		)
		if passwordResetHandlerError != nil {
			log.Fatalf("Failed to initialize password reset handler: %v", passwordResetHandlerError)
		}
		passwordResetHandler = initializedPasswordResetHandler

		healthProfileRepository, healthRepoError := repositories.NewGormHealthProfileRepository(databaseConnection)
		if healthRepoError != nil {
			log.Fatalf("Failed to initialize health profile repository: %v", healthRepoError)
		}

		initializedHealthProfileHandler, healthHandlerError := handlers.NewHealthProfileHandler(
			healthProfileRepository,
			userSessionRepository,
			jwtSecret,
		)
		if healthHandlerError != nil {
			log.Fatalf("Failed to initialize health profile handler: %v", healthHandlerError)
		}
		healthProfileHandler = initializedHealthProfileHandler

		nutritionPreferenceRepository, nutritionRepoError := repositories.NewGormNutritionPreferenceRepository(databaseConnection)
		if nutritionRepoError != nil {
			log.Fatalf("Failed to initialize nutrition preference repository: %v", nutritionRepoError)
		}

		pyAIServiceBaseURL := strings.TrimSpace(os.Getenv("PY_AI_URL"))
		if pyAIServiceBaseURL == "" {
			pyAIServiceBaseURL = "http://localhost:8000"
		}
		nutritionDefaultsClient := nutrition.NewHTTPPyAINutritionDefaultsClient(pyAIServiceBaseURL, nil)

		nutritionEmbeddingClient := nutrition.NewHTTPNutritionEmbeddingClient(pyAIServiceBaseURL, nil)
		database.StartNutritionEmbeddingBackfill(databaseConnection, nutritionEmbeddingClient)

		initializedNutritionPreferenceHandler, nutritionHandlerError := handlers.NewNutritionPreferenceHandler(
			nutritionPreferenceRepository,
			healthProfileRepository,
			userSessionRepository,
			jwtSecret,
			nutritionDefaultsClient,
		)
		if nutritionHandlerError != nil {
			log.Fatalf("Failed to initialize nutrition preference handler: %v", nutritionHandlerError)
		}
		nutritionPreferenceHandler = initializedNutritionPreferenceHandler

		nutritionCatalogRepository, catalogRepoError := repositories.NewGormNutritionCatalogRepository(databaseConnection)
		if catalogRepoError != nil {
			log.Fatalf("Failed to initialize nutrition catalog repository: %v", catalogRepoError)
		}

		nutritionCommunityRepository, communityRepoError := repositories.NewGormNutritionCommunityRepository(databaseConnection)
		if communityRepoError != nil {
			log.Fatalf("Failed to initialize nutrition community repository: %v", communityRepoError)
		}

		recipeAIClient := nutrition.NewHTTPRecipeAIClient(pyAIServiceBaseURL, nil)

		initializedNutritionRecipeHandler, recipeHandlerError := handlers.NewNutritionRecipeHandler(
			nutritionCatalogRepository,
			healthProfileRepository,
			nutritionPreferenceRepository,
			userSessionRepository,
			jwtSecret,
			recipeAIClient,
		)
		if recipeHandlerError != nil {
			log.Fatalf("Failed to initialize nutrition recipe handler: %v", recipeHandlerError)
		}
		initializedNutritionRecipeHandler.SetEmbeddingClient(nutritionEmbeddingClient)
		initializedNutritionRecipeHandler.SetNutritionCommunityRepository(nutritionCommunityRepository)
		nutritionRecipeHandler = initializedNutritionRecipeHandler

		nutritionMealPlanRepository, mealPlanRepoError := repositories.NewGormNutritionMealPlanRepository(databaseConnection)
		if mealPlanRepoError != nil {
			log.Fatalf("Failed to initialize nutrition meal plan repository: %v", mealPlanRepoError)
		}
		mealPlanAIClient := nutrition.NewHTTPMealPlanAIClient(pyAIServiceBaseURL, nil)

		initializedNutritionMealPlanHandler, mealPlanHandlerError := handlers.NewNutritionMealPlanHandler(
			nutritionMealPlanRepository,
			nutritionCatalogRepository,
			healthProfileRepository,
			nutritionPreferenceRepository,
			userSessionRepository,
			jwtSecret,
			recipeAIClient,
			mealPlanAIClient,
		)
		if mealPlanHandlerError != nil {
			log.Fatalf("Failed to initialize nutrition meal plan handler: %v", mealPlanHandlerError)
		}
		initializedNutritionMealPlanHandler.SetEmbeddingClient(nutritionEmbeddingClient)
		initializedNutritionMealPlanHandler.SetNutritionCommunityRepository(nutritionCommunityRepository)
		nutritionMealPlanHandler = initializedNutritionMealPlanHandler

		initializedNutritionShoppingListHandler, shoppingListHandlerError := handlers.NewNutritionShoppingListHandler(
			nutritionMealPlanRepository,
			nutritionMealPlanRepository,
			nutritionCatalogRepository,
			userSessionRepository,
			jwtSecret,
		)
		if shoppingListHandlerError != nil {
			log.Fatalf("Failed to initialize nutrition shopping list handler: %v", shoppingListHandlerError)
		}
		nutritionShoppingListHandler = initializedNutritionShoppingListHandler

		nutritionLogRepository, nutritionLogRepoError := repositories.NewGormNutritionLogRepository(databaseConnection)
		if nutritionLogRepoError != nil {
			log.Fatalf("Failed to initialize nutrition log repository: %v", nutritionLogRepoError)
		}
		nutritionAnalysisAIClient := nutrition.NewHTTPNutritionAnalysisAIClient(pyAIServiceBaseURL, nil)

		initializedNutritionAnalysisHandler, nutritionAnalysisHandlerError := handlers.NewNutritionAnalysisHandler(
			nutritionLogRepository,
			nutritionPreferenceRepository,
			nutritionMealPlanRepository,
			healthProfileRepository,
			userSessionRepository,
			jwtSecret,
			nutritionAnalysisAIClient,
		)
		if nutritionAnalysisHandlerError != nil {
			log.Fatalf("Failed to initialize nutrition analysis handler: %v", nutritionAnalysisHandlerError)
		}
		nutritionAnalysisHandler = initializedNutritionAnalysisHandler

		initializedNutritionCommunityHandler, communityHandlerError := handlers.NewNutritionCommunityHandler(
			nutritionCommunityRepository,
			nutritionCatalogRepository,
			nutritionLogRepository,
			nutritionPreferenceRepository,
			healthProfileRepository,
			userSessionRepository,
			jwtSecret,
		)
		if communityHandlerError != nil {
			log.Fatalf("Failed to initialize nutrition community handler: %v", communityHandlerError)
		}
		initializedNutritionCommunityHandler.SetNutritionEmbeddingClient(nutritionEmbeddingClient)
		nutritionCommunityHandler = initializedNutritionCommunityHandler

		if healthProfileHandler != nil {
			healthProfileHandler.SetNutritionAnalyticsDependencies(
				nutritionLogRepository,
				nutritionPreferenceRepository,
				nutritionMealPlanRepository,
			)
			if nutritionAnalysisHandler != nil {
				nutritionAnalysisHandler.SetWellnessRecalculator(healthProfileHandler.RecalculateWellnessSnapshotForUser)
			}
		}
	}

	applicationMux := CreateApplicationMux(
		userRegistrationHandler,
		userSessionHandler,
		googleOAuthHandler,
		githubOAuthHandler,
		twoFactorHandler,
		passwordResetHandler,
		healthProfileHandler,
		nutritionPreferenceHandler,
		nutritionRecipeHandler,
		nutritionMealPlanHandler,
		nutritionShoppingListHandler,
		nutritionAnalysisHandler,
		nutritionCommunityHandler,
	)

	rateLimitSecret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if rateLimitSecret == "" {
		rateLimitSecret = strings.TrimSpace(os.Getenv("ACCESS_TOKEN_SECRET"))
	}
	rateLimiter := middleware.NewSlidingWindowRateLimiter(
		middleware.ResolveRateLimitMaxRequestsFromEnv(),
		0,
		rateLimitSecret,
	)

	server := &http.Server{Addr: ":8080", Handler: rateLimiter.Wrap(applicationMux)}
	tlsCertificateFile := strings.TrimSpace(os.Getenv("TLS_CERT_FILE"))
	tlsPrivateKeyFile := strings.TrimSpace(os.Getenv("TLS_KEY_FILE"))
	if tlsCertificateFile != "" || tlsPrivateKeyFile != "" {
		if tlsCertificateFile == "" || tlsPrivateKeyFile == "" {
			log.Fatal("TLS_CERT_FILE and TLS_KEY_FILE must both be configured")
		}
		log.Println("Server is running with TLS on https://localhost:8080")
		log.Fatal(server.ListenAndServeTLS(tlsCertificateFile, tlsPrivateKeyFile))
	}

	log.Println("Server is running on http://localhost:8080")
	log.Fatal(server.ListenAndServe())
}
