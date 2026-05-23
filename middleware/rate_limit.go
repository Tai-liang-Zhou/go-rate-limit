package middleware

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis_rate/v10"
	"github.com/redis/go-redis/v9"
)

type RateLimiter struct {
	limiter    *redis_rate.Limiter
	defaultRPS int
	userLimits map[string]int
}

// NewRateLimiter creates a RateLimiter.
// defaultRPS applies to any user not listed in userLimits.
func NewRateLimiter(rdb *redis.Client, defaultRPS int, userLimits map[string]int) *RateLimiter {
	return &RateLimiter{
		limiter:    redis_rate.NewLimiter(rdb),
		defaultRPS: defaultRPS,
		userLimits: userLimits,
	}
}

func (rl *RateLimiter) rpsFor(userID string) int {
	if rps, ok := rl.userLimits[userID]; ok {
		return rps
	}
	return rl.defaultRPS
}

// RateLimit applies GCRA per user_id.
// Each user's limit is looked up from userLimits; falls back to defaultRPS.
// All pods share state via Redis, so limits are enforced correctly across K8s replicas.
func (rl *RateLimiter) RateLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := c.GetString("user_id")
		rps := rl.rpsFor(userID)
		key := "rate_limit:" + userID

		res, err := rl.limiter.Allow(context.Background(), key, redis_rate.PerSecond(rps))
		if err != nil {
			// Fail open: Redis unavailable, skip rate limiting to keep API alive.
			// Log the error for alerting; restore enforcement once Redis recovers.
			log.Printf("[rate_limit] Redis error for user %s, failing open: %v", userID, err)
			c.Next()
			return
		}

		c.Header("X-RateLimit-Limit", fmt.Sprintf("%d", rps))
		c.Header("X-RateLimit-Remaining", fmt.Sprintf("%d", res.Remaining))
		c.Header("X-RateLimit-Reset", fmt.Sprintf("%d", time.Now().Add(res.ResetAfter).Unix()))

		if res.Allowed == 0 {
			c.Header("Retry-After", fmt.Sprintf("%.3f", res.RetryAfter.Seconds()))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
			return
		}

		c.Next()
	}
}
