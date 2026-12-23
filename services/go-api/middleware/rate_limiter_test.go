// This file contains unit tests for SlidingWindowRateLimiter covering per-user/IP rate limits,
// 429 Too Many Requests responses, window expiration recovery, and /health exemption.
package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"nutrysync/go-api/auth"
)

func TestSlidingWindowRateLimiterBlocksRapidRequestsAndRecoversAfterWindow(t *testing.T) {
	currentTime := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	limiter := NewSlidingWindowRateLimiter(3, 1*time.Minute, "test-jwt-secret")
	limiter.nowFn = func() time.Time { return currentTime }

	handler := limiter.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	tokenUserA, err := auth.GenerateSignedAccessToken("user-a", "sess-a", "test-jwt-secret", 15*time.Minute)
	if err != nil {
		t.Fatalf("failed to sign token for user A: %v", err)
	}
	tokenUserB, err := auth.GenerateSignedAccessToken("user-b", "sess-b", "test-jwt-secret", 15*time.Minute)
	if err != nil {
		t.Fatalf("failed to sign token for user B: %v", err)
	}

	// First 3 requests for User A succeed
	for attempt := 1; attempt <= 3; attempt++ {
		req := httptest.NewRequest(http.MethodGet, "/api/health/dashboard", nil)
		req.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: tokenUserA})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK on request %d for User A, got %d", attempt, rec.Code)
		}
	}

	// 4th request within 1 minute for User A is blocked with 429
	blockedReq := httptest.NewRequest(http.MethodGet, "/api/health/dashboard", nil)
	blockedReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: tokenUserA})
	blockedRec := httptest.NewRecorder()
	handler.ServeHTTP(blockedRec, blockedReq)
	if blockedRec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 Too Many Requests on 4th request for User A, got %d", blockedRec.Code)
	}
	if blockedRec.Header().Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header on 429 response")
	}

	// User B is unaffected by User A's rate limit
	userBReq := httptest.NewRequest(http.MethodGet, "/api/health/dashboard", nil)
	userBReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: tokenUserB})
	userBRec := httptest.NewRecorder()
	handler.ServeHTTP(userBRec, userBReq)
	if userBRec.Code != http.StatusOK {
		t.Fatalf("expected User B to remain unaffected (200 OK), got %d", userBRec.Code)
	}

	// Advance clock past the 1-minute window -> User A is allowed again
	currentTime = currentTime.Add(61 * time.Second)
	recoveredReq := httptest.NewRequest(http.MethodGet, "/api/health/dashboard", nil)
	recoveredReq.AddCookie(&http.Cookie{Name: auth.AccessTokenCookieName, Value: tokenUserA})
	recoveredRec := httptest.NewRecorder()
	handler.ServeHTTP(recoveredRec, recoveredReq)
	if recoveredRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK after 1-minute window elapsed, got %d", recoveredRec.Code)
	}
}

func TestSlidingWindowRateLimiterExemptsHealthEndpoint(t *testing.T) {
	limiter := NewSlidingWindowRateLimiter(1, 1*time.Minute, "test-jwt-secret")
	handler := limiter.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		req.RemoteAddr = "127.0.0.1:50000"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected /health to be exempt from rate limiting, got %d on call %d", rec.Code, i+1)
		}
	}
}
