package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// Creates a random, single-use approval token.
// Only its hash is stored in the database.
func createTAApprovalToken(db *sql.DB, userID int64) (string, error) {
	randomBytes := make([]byte, 32)

	if _, err := rand.Read(randomBytes); err != nil {
		return "", err
	}

	token := hex.EncodeToString(randomBytes)

	hash := sha256.Sum256([]byte(token))
	tokenHash := hex.EncodeToString(hash[:])

	_, err := db.Exec(
		`INSERT INTO ta_approval_requests
		 (user_id, token_hash, expires_at)
		 VALUES ($1, $2, $3)`,
		userID,
		tokenHash,
		time.Now().Add(24*time.Hour),
	)

	if err != nil {
		return "", err
	}

	return token, nil
}

// Displays a confirmation page when an approval link is opened.
func approvalPageHandler(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := c.Query("token")
		decision := c.Query("decision")

		if token == "" || (decision != "approve" && decision != "reject") {
			c.String(http.StatusBadRequest, "Invalid approval link")
			return
		}

		hash := sha256.Sum256([]byte(token))
		tokenHash := hex.EncodeToString(hash[:])

		var requestID int
		var expiresAt time.Time
		var usedAt sql.NullTime

		err := db.QueryRow(
			`SELECT id, expires_at, used_at
			 FROM ta_approval_requests
			 WHERE token_hash = $1`,
			tokenHash,
		).Scan(&requestID, &expiresAt, &usedAt)

		if err != nil || usedAt.Valid || time.Now().After(expiresAt) {
			c.String(http.StatusGone, "This approval link is invalid, expired, or already used.")
			return
		}

		page := fmt.Sprintf(`
			<!DOCTYPE html>
			<html>
			<head>
				<title>TA Request Confirmation</title>
				<style>
					body {
						font-family: Arial, sans-serif;
						background: #1e1e2e;
						color: white;
						text-align: center;
						padding: 80px 20px;
					}
					.container {
						max-width: 450px;
						margin: auto;
						background: #2a2a3d;
						padding: 35px;
						border-radius: 12px;
					}
					button {
						padding: 12px 25px;
						margin-top: 20px;
						border: none;
						border-radius: 7px;
						cursor: pointer;
						font-size: 16px;
					}
				</style>
			</head>
			<body>
				<div class="container">
					<h2>TA Request Confirmation</h2>
					<p>You are about to <strong>%s</strong> this TA request.</p>
					<form method="POST" action="/api/ta-approval/confirm">
						<input type="hidden" name="token" value="%s">
						<input type="hidden" name="decision" value="%s">
						<button type="submit">Confirm %s</button>
					</form>
				</div>
			</body>
			</html>
		`,
			decision,
			token,
			decision,
			decision,
		)

		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(page))
	}
}

func processTAApprovalHandler(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := c.PostForm("token")
		decision := c.PostForm("decision")

		if token == "" || (decision != "approve" && decision != "reject") {
			c.String(http.StatusBadRequest, "Invalid request")
			return
		}

		hash := sha256.Sum256([]byte(token))
		tokenHash := hex.EncodeToString(hash[:])

		tx, err := db.Begin()
		if err != nil {
			c.String(http.StatusInternalServerError, "Could not process request")
			return
		}
		defer tx.Rollback()

		var requestID int
		var userID int64
		var expiresAt time.Time
		var usedAt sql.NullTime

		err = tx.QueryRow(
			`SELECT id, user_id, expires_at, used_at
			 FROM ta_approval_requests
			 WHERE token_hash = $1
			 FOR UPDATE`,
			tokenHash,
		).Scan(&requestID, &userID, &expiresAt, &usedAt)

		if err != nil {
			log.Printf("TA approval token lookup failed: %v", err)
			c.String(http.StatusGone, "This approval link is invalid or no longer exists.")
			return
		}

		if usedAt.Valid {
			log.Printf("TA approval request %d was already used", requestID)
			c.String(http.StatusGone, "This approval link has already been used.")
			return
		}

		if time.Now().After(expiresAt) {
			log.Printf("TA approval request %d expired at %v", requestID, expiresAt)
			c.String(http.StatusGone, "This approval link has expired.")
			return
		}

		if decision == "approve" {
			_, err = tx.Exec(
				`UPDATE users
				 SET role = 'ta', ta_approved = TRUE, role_selected = TRUE
				 WHERE id = $1`,
				userID,
			)
		} else {
			_, err = tx.Exec(
				`UPDATE users
				 SET role = 'student', ta_approved = FALSE, role_selected = TRUE
				 WHERE id = $1`,
				userID,
			)
		}

		if err != nil {
			log.Printf("Failed to update user role: %v", err)
			c.String(http.StatusInternalServerError, "Could not update user role")
			return
		}

		approvalDecision := "rejected"
		if decision == "approve" {
			approvalDecision = "approved"
		}

		// IMPORTANT: Only mark the specific request as used.
		_, err = tx.Exec(
			`UPDATE ta_approval_requests
			 SET used_at = NOW(), decision = $1
			 WHERE id = $2 AND used_at IS NULL`,
			approvalDecision,
			requestID,
		)

		if err != nil {
			log.Printf("Failed to save TA approval decision: %v", err)
			c.String(http.StatusInternalServerError, "Could not save decision")
			return
		}

		if err := tx.Commit(); err != nil {
			log.Printf("Failed to commit TA approval: %v", err)
			c.String(http.StatusInternalServerError, "Could not complete decision")
			return
		}

		if decision == "approve" {
			c.String(http.StatusOK, "TA request approved successfully! The user now has TA privileges.")
		} else {
			c.String(http.StatusOK, "TA request rejected successfully.")
		}
	}
}
