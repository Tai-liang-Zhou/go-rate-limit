package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

type TokenHandler struct {
	jwtSecret []byte
}

func NewTokenHandler(secret []byte) *TokenHandler {
	return &TokenHandler{jwtSecret: secret}
}

// GenerateToken godoc
// GET /token?user_id=alice
func (h *TokenHandler) GenerateToken(c *gin.Context) {
	userID := c.Query("user_id")
	if userID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "user_id is required"})
		return
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"user_id": userID,
		"exp":     time.Now().Add(time.Hour).Unix(),
	})

	tokenStr, err := token.SignedString(h.jwtSecret)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate token"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"token": tokenStr})
}

// Hello godoc
// GET /api/v1/hello  (requires JWT + rate limit)
func Hello(c *gin.Context) {
	userID := c.GetString("user_id")
	c.JSON(http.StatusOK, gin.H{
		"message": "hello",
		"user_id": userID,
	})
}

// Profile godoc
// GET /api/v1/profile  (requires JWT + rate limit)
func Profile(c *gin.Context) {
	userID := c.GetString("user_id")
	c.JSON(http.StatusOK, gin.H{
		"user_id":    userID,
		"created_at": time.Now().Format(time.RFC3339),
	})
}
