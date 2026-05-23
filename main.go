package main

import (
	"log"
	"os"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"go-rate-limit/handler"
	"go-rate-limit/middleware"
)

func main() {
	jwtSecret := []byte(os.Getenv("JWT_SECRET"))
	if len(jwtSecret) == 0 {
		log.Fatal("JWT_SECRET environment variable is required")
	}

	redisAddr := os.Getenv("REDIS_ADDR")
	if redisAddr == "" {
		redisAddr = "localhost:6379"
	}

	rdb := redis.NewClient(&redis.Options{Addr: redisAddr})

	// Per-user rate limit overrides (req/s).
	// Users not listed here get defaultRPS.
	userLimits := map[string]int{
		"alice": 100, // premium user
		"bob":   5,   // restricted user
	}
	limiter := middleware.NewRateLimiter(rdb, 10, userLimits)

	tokenHandler := handler.NewTokenHandler(jwtSecret)

	r := gin.Default()

	// Public: generate JWT token for testing
	r.GET("/token", tokenHandler.GenerateToken)

	// Protected: JWT auth + per-user GCRA rate limit
	api := r.Group("/api/v1")
	api.Use(middleware.JWTAuth(jwtSecret))
	api.Use(limiter.RateLimit())
	{
		api.GET("/hello", handler.Hello)
		api.GET("/profile", handler.Profile)
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("Server listening on :%s", port)
	if err := r.Run(":" + port); err != nil {
		log.Fatal(err)
	}
}
