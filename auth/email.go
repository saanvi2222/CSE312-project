
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"
	"strings"
)

// Sends an email containing TA approval and rejection links.
func sendTARequestEmail(username string, token string) error {
	apiKey := os.Getenv("RESEND_API_KEY")
	adminEmails := strings.Split(os.Getenv("TA_APPROVAL_EMAIL"), ",")

	for i := range adminEmails {
		adminEmails[i] = strings.TrimSpace(adminEmails[i])
	}

	if apiKey == "" || len(adminEmails) == 0 || adminEmails[0] == "" {
    return fmt.Errorf("email environment variables are missing")
}

	baseURL := "http://localhost:8080/api/ta-approval"

	approveURL := fmt.Sprintf(
		"%s?token=%s&decision=approve",
		baseURL,
		token,
	)

	rejectURL := fmt.Sprintf(
		"%s?token=%s&decision=reject",
		baseURL,
		token,
	)

	emailData := map[string]interface{}{
		"from":    "Office Hours Studio <onboarding@resend.dev>",
		"to":      adminEmails,
		"subject": "New TA Role Request",
		"html": fmt.Sprintf(`
			<h2>New TA Request</h2>
			<p>User <strong>%s</strong> has requested the Teaching Assistant role.</p>
			<p>This request is currently pending your approval.</p>

			<p>
				<a href="%s"
				   style="background:#198754;color:white;padding:12px 20px;text-decoration:none;border-radius:6px;">
					Approve TA
				</a>
			</p>

			<p>
				<a href="%s"
				   style="background:#dc3545;color:white;padding:12px 20px;text-decoration:none;border-radius:6px;">
					Reject TA
				</a>
			</p>

			<p>These links expire in 24 hours.</p>
		`, username, approveURL, rejectURL),
	}

	jsonData, err := json.Marshal(emailData)
	if err != nil {
		return err
	}

	req, err := http.NewRequest(
		http.MethodPost,
		"https://api.resend.com/emails",
		bytes.NewBuffer(jsonData),
	)
	if err != nil {
		return err
	}

	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{
		Timeout: 10 * time.Second,
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Resend returned status %s", resp.Status)
	}

	return nil
}
