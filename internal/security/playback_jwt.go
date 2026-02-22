package security

import (
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func SignPlaybackJWT(signKey string, lineID int64, streamID string, maxConnections int, lbID string) (string, error) {
	if signKey == "" {
		return "", fmt.Errorf("missing JWT signing key")
	}
	claims := jwt.MapClaims{
		"line_id":         lineID,
		"stream_id":       streamID,
		"max_connections": maxConnections,
		"exp":             time.Now().Add(3 * time.Minute).Unix(),
		"iat":             time.Now().Unix(),
	}
	if lbID != "" {
		claims["lb_id"] = lbID
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(signKey))
}
