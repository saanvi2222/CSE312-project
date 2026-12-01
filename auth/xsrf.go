package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

const (
	xsrfSessionCookieName = "xsrf_session"
	xsrfTokenHeaderName   = "X-XSRF-Token"
	xsrfSessionMaxAge     = 24 * 60 * 60
)

func ensureXSRFSessionsTable(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS xsrf_sessions (
			session_id_hash TEXT PRIMARY KEY,
			user_id BIGINT NULL,
			token TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			expires_at TIMESTAMPTZ NOT NULL
		)
	`)
	if err != nil {
		return err
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS xsrf_sessions_user_id_idx ON xsrf_sessions(user_id)`)
	return err
}

func newXSRFRandomValue() (string, error) {
	value := make([]byte, 32) // 256 bits of entropy; the requirement is at least 80 bits.
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("generate XSRF random value: %w", err)
	}
	return hex.EncodeToString(value), nil
}

func hashXSRFSessionID(sessionID string) string {
	hash := sha256.Sum256([]byte(sessionID))
	return hex.EncodeToString(hash[:])
}

func readXSRFSessionID(c *gin.Context) (string, bool) {
	var sessionID string
	count := 0
	for _, cookie := range c.Request.Cookies() {
		if cookie.Name == xsrfSessionCookieName {
			count++
			sessionID = cookie.Value
		}
	}
	return sessionID, count == 1 && sessionID != ""
}

func setXSRFSessionCookie(c *gin.Context, sessionID string) {
	c.SetSameSite(http.SameSiteLaxMode)
	secure := c.GetHeader("X-Forwarded-Proto") == "https"
	c.SetCookie(xsrfSessionCookieName, sessionID, xsrfSessionMaxAge, "/", "", secure, true)
}

func clearXSRFSessionCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	secure := c.GetHeader("X-Forwarded-Proto") == "https"
	c.SetCookie(xsrfSessionCookieName, "", -1, "/", "", secure, true)
}

func verifyXSRFRequest(db *sql.DB, c *gin.Context, expectedUserID *int64) bool {
	sessionID, ok := readXSRFSessionID(c)
	if !ok {
		return false
	}
	tokens := c.Request.Header.Values(xsrfTokenHeaderName)
	if len(tokens) != 1 || tokens[0] == "" {
		return false
	}

	var storedToken string
	var storedUserID sql.NullInt64
	var expiresAt time.Time
	err := db.QueryRow(
		`SELECT token, user_id, expires_at
		 FROM xsrf_sessions
		 WHERE session_id_hash = $1`,
		hashXSRFSessionID(sessionID),
	).Scan(&storedToken, &storedUserID, &expiresAt)
	if err != nil || !time.Now().Before(expiresAt) {
		return false
	}
	if expectedUserID != nil && (!storedUserID.Valid || storedUserID.Int64 != *expectedUserID) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(storedToken), []byte(tokens[0])) == 1
}

func bindXSRFSessionToUser(db *sql.DB, c *gin.Context, userID int64) error {
	sessionID, ok := readXSRFSessionID(c)
	if !ok {
		return errors.New("missing XSRF session cookie")
	}
	newToken, err := newXSRFRandomValue()
	if err != nil {
		return err
	}
	result, err := db.Exec(
		`UPDATE xsrf_sessions
		 SET user_id = $1, token = $2, expires_at = NOW() + INTERVAL '24 hours'
		 WHERE session_id_hash = $3 AND expires_at > NOW()`,
		userID, newToken, hashXSRFSessionID(sessionID),
	)
	if err != nil {
		return fmt.Errorf("bind XSRF session to user: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return errors.New("XSRF session expired or not found")
	}
	setXSRFSessionCookie(c, sessionID)
	return nil
}

func invalidateXSRFSession(db *sql.DB, c *gin.Context) error {
	sessionID, ok := readXSRFSessionID(c)
	if !ok {
		clearXSRFSessionCookie(c)
		return nil
	}
	_, err := db.Exec(`DELETE FROM xsrf_sessions WHERE session_id_hash = $1`, hashXSRFSessionID(sessionID))
	clearXSRFSessionCookie(c)
	return err
}

func authenticatedUserIDFromRequest(c *gin.Context, pubKey *rsa.PublicKey) (int64, error) {
	tokenCookie, err := c.Cookie("token")
	if err != nil || tokenCookie == "" {
		return 0, errors.New("missing authentication cookie")
	}
	claims := &UserClaims{}
	parsedToken, err := jwt.ParseWithClaims(tokenCookie, claims, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodRSA); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return pubKey, nil
	}, jwt.WithValidMethods([]string{"RS256"}))
	if err != nil || parsedToken == nil || !parsedToken.Valid {
		return 0, errors.New("invalid authentication token")
	}
	userID, err := strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil || userID <= 0 {
		return 0, errors.New("invalid user ID in authentication token")
	}
	return userID, nil
}
