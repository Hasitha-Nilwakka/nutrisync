// Package middleware provides HTTP middleware for NutriSync's Go Core API,
// including a per-user/per-IP sliding-window rate limiter to prevent API abuse.
package middleware

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"nutrysync/go-api/auth"
)

const (
	defaultRateLimitMaxRequests = 60
	defaultRateLimitWindow      = 1 * time.Minute
)

// SlidingWindowRateLimiter enforces a thread-safe per-user (via validated access_token JWT)
// or per-IP sliding-window request limit over a configurable time window.
type SlidingWindowRateLimiter struct {
	maxRequests int
	window      time.Duration
	jwtSecret   string
	nowFn       func() time.Time

	mutex       sync.Mutex
	requestLogs map[string][]time.Time
}

// NewSlidingWindowRateLimiter constructs a SlidingWindowRateLimiter with the given limit, window, and JWT secret.
// Falls back to 60 requests per 1 minute when non-positive values are provided.
func NewSlidingWindowRateLimiter(maxRequests int, window time.Duration, jwtSecret string) *SlidingWindowRateLimiter {
	if maxRequests <= 0 {
		maxRequests = defaultRateLimitMaxRequests
	}
	if window <= 0 {
		window = defaultRateLimitWindow
	}
	return &SlidingWindowRateLimiter{
		maxRequests: maxRequests,
		window:      window,
		jwtSecret:   strings.TrimSpace(jwtSecret),
		nowFn:       time.Now,
		requestLogs: make(map[string][]time.Time),
	}
}

// ResolveRateLimitMaxRequestsFromEnv reads RATE_LIMIT_MAX_REQUESTS from the environment,
// returning defaultRateLimitMaxRequests (60) if unset or invalid.
func ResolveRateLimitMaxRequestsFromEnv() int {
	rawValue := strings.TrimSpace(os.Getenv("RATE_LIMIT_MAX_REQUESTS"))
	if rawValue == "" {
		return defaultRateLimitMaxRequests
	}
	parsed, err := strconv.Atoi(rawValue)
	if err != nil || parsed <= 0 {
		return defaultRateLimitMaxRequests
	}
	return parsed
}

// extractClientIdentifier derives a rate-limit key scoped to the authenticated userID when a valid
// access_token cookie is present, or falls back to the client IP address.
func (limiter *SlidingWindowRateLimiter) extractClientIdentifier(request *http.Request) string {
	if limiter.jwtSecret != "" {
		if accessCookie, err := request.Cookie(auth.AccessTokenCookieName); err == nil && accessCookie != nil {
			if claims, verifyErr := auth.VerifyAndParseAccessToken(accessCookie.Value, limiter.jwtSecret); verifyErr == nil && claims != nil {
				if trimmedSubject := strings.TrimSpace(claims.Subject); trimmedSubject != "" {
					return "user:" + trimmedSubject
				}
			}
		}
	}

	if forwardedFor := strings.TrimSpace(request.Header.Get("X-Forwarded-For")); forwardedFor != "" {
		firstHop := strings.TrimSpace(strings.Split(forwardedFor, ",")[0])
		if firstHop != "" {
			return "ip:" + firstHop
		}
	}

	host, _, splitErr := net.SplitHostPort(strings.TrimSpace(request.RemoteAddr))
	if splitErr == nil && host != "" {
		return "ip:" + host
	}
	if trimmedAddr := strings.TrimSpace(request.RemoteAddr); trimmedAddr != "" {
		return "ip:" + trimmedAddr
	}
	return "ip:unknown"
}

// AllowRequest checks and records a request timestamp for clientKey, returning (allowed, remaining, retryAfterSeconds).
func (limiter *SlidingWindowRateLimiter) AllowRequest(clientKey string) (bool, int, int) {
	now := limiter.nowFn().UTC()
	cutoff := now.Add(-limiter.window)

	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()

	timestamps := limiter.requestLogs[clientKey]
	validStartIndex := 0
	for validStartIndex < len(timestamps) && !timestamps[validStartIndex].After(cutoff) {
		validStartIndex++
	}
	activeTimestamps := append([]time.Time(nil), timestamps[validStartIndex:]...)

	if len(activeTimestamps) >= limiter.maxRequests {
		limiter.requestLogs[clientKey] = activeTimestamps
		oldest := activeTimestamps[0]
		retryDuration := oldest.Add(limiter.window).Sub(now)
		retrySeconds := int(retryDuration.Seconds())
		if retryDuration%time.Second != 0 || retrySeconds < 1 {
			retrySeconds++
		}
		return false, 0, retrySeconds
	}

	activeTimestamps = append(activeTimestamps, now)
	limiter.requestLogs[clientKey] = activeTimestamps
	remaining := limiter.maxRequests - len(activeTimestamps)
	return true, remaining, 0
}

// Wrap wraps an http.Handler with per-user/per-IP sliding-window rate limiting,
// exempting /health liveness checks.
func (limiter *SlidingWindowRateLimiter) Wrap(next http.Handler) http.Handler {
	if limiter == nil {
		return next
	}

	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/health" {
			next.ServeHTTP(responseWriter, request)
			return
		}

		clientKey := limiter.extractClientIdentifier(request)
		allowed, remaining, retryAfterSeconds := limiter.AllowRequest(clientKey)

		responseWriter.Header().Set("X-RateLimit-Limit", strconv.Itoa(limiter.maxRequests))
		responseWriter.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))

		if !allowed {
			responseWriter.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds))
			responseWriter.Header().Set("Content-Type", "application/json")
			responseWriter.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(responseWriter).Encode(map[string]string{
				"error":   "rate limit exceeded",
				"message": "Too many requests; please wait a moment before trying again.",
			})
			return
		}

		next.ServeHTTP(responseWriter, request)
	})
}
