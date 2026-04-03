package security

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func SignPlaybackJWT(signKey string, lineID int64, streamID string, maxConnections int, lbID string, lbBaseURL string, uaHash string, ttl time.Duration) (string, error) {
	return SignPlaybackJWTWithExtraClaims(signKey, lineID, streamID, maxConnections, lbID, lbBaseURL, uaHash, ttl, nil)
}

func SignPlaybackJWTWithExtraClaims(signKey string, lineID int64, streamID string, maxConnections int, lbID string, lbBaseURL string, uaHash string, ttl time.Duration, extraClaims map[string]any) (string, error) {
	if signKey == "" {
		return "", fmt.Errorf("missing JWT signing key")
	}
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	claims := jwt.MapClaims{
		"line_id":         lineID,
		"stream_id":       streamID,
		"max_connections": maxConnections,
		"exp":             time.Now().Add(ttl).Unix(),
		"iat":             time.Now().Unix(),
	}
	if lbID != "" {
		claims["lb_id"] = lbID
	}
	if strings.TrimSpace(lbBaseURL) != "" {
		claims["lb_base_url"] = strings.TrimSpace(lbBaseURL)
	}
	if strings.TrimSpace(uaHash) != "" {
		claims["ua_hash"] = strings.TrimSpace(strings.ToLower(uaHash))
	}
	for key, value := range extraClaims {
		k := strings.TrimSpace(key)
		if k == "" {
			continue
		}
		claims[k] = value
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(signKey))
}

func PlaybackUserAgentHash(userAgent string) string {
	normalized := strings.TrimSpace(strings.ToLower(userAgent))
	if normalized == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

func ValidatePlaybackJWT(tokenString, signKey string) (jwt.MapClaims, error) {
	if strings.TrimSpace(signKey) == "" {
		return nil, fmt.Errorf("missing jwt sign key")
	}
	tokenString = strings.TrimSpace(tokenString)
	if tokenString == "" {
		return nil, fmt.Errorf("missing token")
	}
	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return []byte(signKey), nil
	})
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok || !token.Valid {
		return nil, fmt.Errorf("invalid claims")
	}
	return claims, nil
}
