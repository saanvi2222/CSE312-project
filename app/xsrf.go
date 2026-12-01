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
	"time"

	"github.com/gin-gonic/gin"
)

const (
	xsrfSessionCookieName = "xsrf_session"
	xsrfTokenHeaderName   = "X-XSRF-Token"
	xsrfSessionMaxAge     = 24 * 60 * 60
)

// ensureXSRFSessionsTable creates the server-side store shared by the app and auth services.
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
	// 32 random bytes = 256 bits of entropy (well above the 80-bit requirement).
	value := make([]byte, 32)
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

// ensureXSRFSession returns a token associated with this browser session and, when present,
// the authenticated user. Guests have a NULL user_id. The raw token is kept server-side so
// it can be embedded into each page rendered for this session.
func ensureXSRFSession(db *sql.DB, c *gin.Context, userID *int64) (string, error) {
	c.Header("Cache-Control", "no-store")
	sessionID, hasCookie := readXSRFSessionID(c)
	if hasCookie {
		hash := hashXSRFSessionID(sessionID)
		var storedToken string
		var storedUserID sql.NullInt64
		var expiresAt time.Time
		err := db.QueryRow(
			`SELECT token, user_id, expires_at
			 FROM xsrf_sessions
			 WHERE session_id_hash = $1`,
			hash,
		).Scan(&storedToken, &storedUserID, &expiresAt)

		if err == nil && time.Now().Before(expiresAt) {
			userMatches := userID == nil && !storedUserID.Valid
			if userID != nil && storedUserID.Valid && storedUserID.Int64 == *userID {
				userMatches = true
			}
			if userMatches {
				return storedToken, nil
			}
			_, _ = db.Exec(`DELETE FROM xsrf_sessions WHERE session_id_hash = $1`, hash)
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("load XSRF session: %w", err)
		} else {
			_, _ = db.Exec(`DELETE FROM xsrf_sessions WHERE session_id_hash = $1`, hash)
		}
	}

	newSessionID, err := newXSRFRandomValue()
	if err != nil {
		return "", err
	}
	newToken, err := newXSRFRandomValue()
	if err != nil {
		return "", err
	}

	var dbUserID any
	if userID != nil {
		dbUserID = *userID
	}
	_, err = db.Exec(
		`INSERT INTO xsrf_sessions (session_id_hash, user_id, token, expires_at)
		 VALUES ($1, $2, $3, NOW() + INTERVAL '24 hours')`,
		hashXSRFSessionID(newSessionID), dbUserID, newToken,
	)
	if err != nil {
		return "", fmt.Errorf("create XSRF session: %w", err)
	}

	setXSRFSessionCookie(c, newSessionID)
	// Opportunistically remove expired sessions so the table does not grow indefinitely.
	_, _ = db.Exec(`DELETE FROM xsrf_sessions WHERE expires_at <= NOW()`)
	return newToken, nil
}

// verifyXSRFRequest checks the browser's session cookie and the token returned in the header.
// expectedUserID=nil is used for guest-capable endpoints such as login and registration.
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

// bindXSRFSessionToUser upgrades the guest/browser session after successful login and rotates
// the token so a pre-login token cannot be reused for authenticated actions.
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
	return nil
}

func invalidateXSRFSession(db *sql.DB, c *gin.Context) error {
	sessionID, ok := readXSRFSessionID(c)
	if !ok {
		clearXSRFSessionCookie(c)
		return nil
	}
	_, err := db.Exec(
		`DELETE FROM xsrf_sessions WHERE session_id_hash = $1`,
		hashXSRFSessionID(sessionID),
	)
	clearXSRFSessionCookie(c)
	return err
}

// currentPageUserID returns the user ID for a valid auth cookie, or nil for a guest page.
func currentPageUserID(c *gin.Context, db *sql.DB, pubKey *rsa.PublicKey) (*int64, error) {
	tokenCookie, err := c.Cookie("token")
	if err != nil || tokenCookie == "" {
		return nil, nil
	}
	username, err := verifyToken(tokenCookie, pubKey)
	if err != nil {
		return nil, nil
	}
	var userID int64
	if err := db.QueryRow(`SELECT id FROM users WHERE username = $1`, username).Scan(&userID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &userID, nil
}
