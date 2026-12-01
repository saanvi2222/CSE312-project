package main

import (
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
}

func GenerateRandomSocketID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func usernameFromRequest(c *gin.Context, pubKey *rsa.PublicKey) (string, bool) {
	tokenCookie, err := c.Cookie("token")
	if err != nil || tokenCookie == "" {
		return "", false
	}
	username, err := verifyToken(tokenCookie, pubKey)
	if err != nil {
		return "", false
	}
	return username, true
}

func resolveActiveRole(role string, roleSelected bool, taApproved bool) (string, bool) {
	if !roleSelected {
		return "", false
	}
	switch role {
	case "student":
		return "Student", true
	case "ta":
		if taApproved {
			return "TA", true
		}
		return "TA Pending", true
	default:
		return "", false
	}
}

func WebSocketHandler(hub *Hub, pubKey *rsa.PublicKey, db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		username, ok := usernameFromRequest(c, pubKey)
		if !ok {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}

		var role string
		var roleSelected bool
		var taApproved bool

		err := db.QueryRow(
			`SELECT role, role_selected, ta_approved
			 FROM users
			 WHERE username = $1`,
			username,
		).Scan(&role, &roleSelected, &taApproved)

		if err != nil {
			log.Println("Failed to retrieve WebSocket user role:", err)
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}

		roleLabel, allowed := resolveActiveRole(role, roleSelected, taApproved)
		if !allowed {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}

		conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			log.Println("websocket upgrade failed:", err)
			return
		}

		client := &Client{
			Conn:     conn,
			Username: username,
			Role:     roleLabel,
			SocketID: GenerateRandomSocketID(),
			Send:     make(chan []byte, 256),
		}

		hub.Register(client)
		go client.WritePump()
		client.ReadPump(hub)
	}
}

func BoardPageHandler(pubKey *rsa.PublicKey, db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		username, ok := usernameFromRequest(c, pubKey)
		if !ok {
			c.Redirect(http.StatusFound, "/login")
			return
		}

		var role string
		var roleSelected bool
		var taApproved bool

		err := db.QueryRow(
			`SELECT role, role_selected, ta_approved
			 FROM users
			 WHERE username = $1`,
			username,
		).Scan(&role, &roleSelected, &taApproved)

		if err != nil {
			log.Println("Failed to retrieve user role for /board:", err)
			c.Redirect(http.StatusFound, "/")
			return
		}

		if _, allowed := resolveActiveRole(role, roleSelected, taApproved); !allowed {
			c.Redirect(http.StatusFound, "/?roleRequired=1")
			return
		}

		c.HTML(http.StatusOK, "board.html", nil)
	}
}
func PersonalBoardPageHandler(pubKey *rsa.PublicKey) gin.HandlerFunc {
	return func(c *gin.Context) {
		username, ok := usernameFromRequest(c, pubKey)
		if !ok {
			c.Redirect(http.StatusFound, "/login")
			return
		}

		c.HTML(http.StatusOK, "personal-board.html", nil)
	}
}
func PersonalBoardDataHandler(pubKey *rsa.PublicKey, db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Verify the user's login token.
		username, ok := usernameFromRequest(c, pubKey)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Not logged in"})
			return
		}

		// Find this user's database ID.
		var userID int
		err := db.QueryRow(
			"SELECT id FROM users WHERE username = $1",
			username,
		).Scan(&userID)

		if err != nil {
			log.Println("Failed to find personal board owner:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not find user"})
			return
		}

		// Create a personal board if this is the user's first visit.
		_, err = db.Exec(
			`INSERT INTO personal_boards (user_id)
			 VALUES ($1)
			 ON CONFLICT (user_id) DO NOTHING`,
			userID,
		)

		if err != nil {
			log.Println("Failed to create personal board:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not create board"})
			return
		}

		// Load only this user's board.
		var strokes []byte
		var texts []byte

		err = db.QueryRow(
			`SELECT strokes, texts
			 FROM personal_boards
			 WHERE user_id = $1`,
			userID,
		).Scan(&strokes, &texts)

		if err != nil {
			log.Println("Failed to load personal board:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not load board"})
			return
		}

		c.Data(
			http.StatusOK,
			"application/json",
			[]byte(`{"strokes":`+string(strokes)+`,"texts":`+string(texts)+`}`),
		)
	}
}
func SavePersonalBoardHandler(pubKey *rsa.PublicKey, db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Verify the user's login token.
		username, ok := usernameFromRequest(c, pubKey)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Not logged in"})
			return
		}

		// Read the board data sent by the browser.
		var request struct {
			Strokes []json.RawMessage `json:"strokes"`
			Texts   []json.RawMessage `json:"texts"`
		}

		if err := c.ShouldBindJSON(&request); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid board data"})
			return
		}

		if request.Strokes == nil || request.Texts == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Strokes and texts must be arrays"})
			return
		}

		strokes, err := json.Marshal(request.Strokes)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid strokes"})
			return
		}

		texts, err := json.Marshal(request.Texts)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid texts"})
			return
		}

		// Find the database ID of the logged-in user.
		var userID int
		err = db.QueryRow(
			"SELECT id FROM users WHERE username = $1",
			username,
		).Scan(&userID)

		if err != nil {
			log.Println("Failed to find personal board owner:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not find user"})
			return
		}

		// Create the board if it does not exist yet.
		_, err = db.Exec(
			`INSERT INTO personal_boards (user_id)
			 VALUES ($1)
			 ON CONFLICT (user_id) DO NOTHING`,
			userID,
		)

		if err != nil {
			log.Println("Failed to create personal board:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not create board"})
			return
		}

		// Save the data only to this user's board.
		_, err = db.Exec(
			`UPDATE personal_boards
			 SET strokes = $1::jsonb,
			     texts = $2::jsonb,
			     updated_at = NOW()
			 WHERE user_id = $3`,
			string(strokes),
			string(texts),
			userID,
		)

		if err != nil {
			log.Println("Failed to save personal board:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not save board"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"message": "Personal board saved"})
	}
}

// AITutorPageHandler displays the private AI Tutor page.
func AITutorPageHandler(pubKey *rsa.PublicKey) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Only logged-in users can access this page.
		_, loggedIn := usernameFromRequest(c, pubKey)
		if !loggedIn {
			c.Redirect(http.StatusSeeOther, "/login")
			return
		}

		c.HTML(http.StatusOK, "ai-tutor.html", gin.H{})
	}
}

// AITutorAskHandler handles private AI Tutor questions.
func AITutorAskHandler(pubKey *rsa.PublicKey) gin.HandlerFunc {
	return func(c *gin.Context) {
		username, loggedIn := usernameFromRequest(c, pubKey)
		if !loggedIn {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Please log in first."})
			return
		}

		var request struct {
			Topic    string `json:"topic"`
			Question string `json:"question"`
		}

		if err := c.ShouldBindJSON(&request); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request."})
			return
		}

		request.Question = strings.TrimSpace(request.Question)
		length := utf8.RuneCountInString(request.Question)

		if length == 0 || length > maxQuestionLen || !IsValidTopic(request.Topic) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Please enter a valid question and topic."})
			return
		}

		if !aiLimiter.Allow(username) {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "Please wait a few seconds before asking again."})
			return
		}

		slides := SlidesForTopic(request.Topic)

		answer, err := AskGemini(tutorPrompt(request.Topic, nil, slides), request.Question)
		if err != nil {
			log.Println("private tutor error:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Sorry, the tutor couldn't answer right now."})
			return
		}

		answer, sources := ResolveCitations(answer, slides)

		c.JSON(http.StatusOK, AIChatMessage{
			MessageType: "ai_answer",
			Username:    username,
			Topic:       request.Topic,
			Text:        answer,
			Sources:     sources,
		})
	}
}
func PersonalBoardPageHandler(pubKey *rsa.PublicKey) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := usernameFromRequest(c, pubKey); !ok {
			c.Redirect(http.StatusFound, "/login")
			return
		}

		c.HTML(http.StatusOK, "personal-board.html", nil)
	}
}
func PersonalBoardDataHandler(pubKey *rsa.PublicKey, db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Verify the user's login token.
		username, ok := usernameFromRequest(c, pubKey)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Not logged in"})
			return
		}

		// Find this user's database ID.
		var userID int
		err := db.QueryRow(
			"SELECT id FROM users WHERE username = $1",
			username,
		).Scan(&userID)

		if err != nil {
			log.Println("Failed to find personal board owner:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not find user"})
			return
		}

		// Create a personal board if this is the user's first visit.
		_, err = db.Exec(
			`INSERT INTO personal_boards (user_id)
			 VALUES ($1)
			 ON CONFLICT (user_id) DO NOTHING`,
			userID,
		)

		if err != nil {
			log.Println("Failed to create personal board:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not create board"})
			return
		}

		// Load only this user's board.
		var strokes []byte
		var texts []byte

		err = db.QueryRow(
			`SELECT strokes, texts
			 FROM personal_boards
			 WHERE user_id = $1`,
			userID,
		).Scan(&strokes, &texts)

		if err != nil {
			log.Println("Failed to load personal board:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not load board"})
			return
		}

		c.Data(
			http.StatusOK,
			"application/json",
			[]byte(`{"strokes":`+string(strokes)+`,"texts":`+string(texts)+`}`),
		)
	}
}
func SavePersonalBoardHandler(pubKey *rsa.PublicKey, db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Verify the user's login token.
		username, ok := usernameFromRequest(c, pubKey)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Not logged in"})
			return
		}

		// Read the board data sent by the browser.
		var request struct {
			Strokes []json.RawMessage `json:"strokes"`
			Texts   []json.RawMessage `json:"texts"`
		}

		if err := c.ShouldBindJSON(&request); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid board data"})
			return
		}

		if request.Strokes == nil || request.Texts == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Strokes and texts must be arrays"})
			return
		}

		strokes, err := json.Marshal(request.Strokes)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid strokes"})
			return
		}

		texts, err := json.Marshal(request.Texts)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid texts"})
			return
		}

		// Find the database ID of the logged-in user.
		var userID int
		err = db.QueryRow(
			"SELECT id FROM users WHERE username = $1",
			username,
		).Scan(&userID)

		if err != nil {
			log.Println("Failed to find personal board owner:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not find user"})
			return
		}

		// Create the board if it does not exist yet.
		_, err = db.Exec(
			`INSERT INTO personal_boards (user_id)
			 VALUES ($1)
			 ON CONFLICT (user_id) DO NOTHING`,
			userID,
		)

		if err != nil {
			log.Println("Failed to create personal board:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not create board"})
			return
		}

		// Save the data only to this user's board.
		_, err = db.Exec(
			`UPDATE personal_boards
			 SET strokes = $1::jsonb,
			     texts = $2::jsonb,
			     updated_at = NOW()
			 WHERE user_id = $3`,
			string(strokes),
			string(texts),
			userID,
		)

		if err != nil {
			log.Println("Failed to save personal board:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not save board"})
			return
		}

		c.JSON(http.StatusOK, gin.H{"message": "Personal board saved"})
	}
}

// AITutorPageHandler displays the private AI Tutor page.
func AITutorPageHandler(pubKey *rsa.PublicKey) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Only logged-in users can access this page.
		_, loggedIn := usernameFromRequest(c, pubKey)
		if !loggedIn {
			c.Redirect(http.StatusSeeOther, "/login")
			return
		}

		c.HTML(http.StatusOK, "ai-tutor.html", gin.H{})
	}
}

// AITutorAskHandler handles private AI Tutor questions.
func AITutorAskHandler(pubKey *rsa.PublicKey) gin.HandlerFunc {
	return func(c *gin.Context) {
		username, loggedIn := usernameFromRequest(c, pubKey)
		if !loggedIn {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Please log in first."})
			return
		}

		var request struct {
			Topic    string `json:"topic"`
			Question string `json:"question"`
		}

		if err := c.ShouldBindJSON(&request); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request."})
			return
		}

		request.Question = strings.TrimSpace(request.Question)
		length := utf8.RuneCountInString(request.Question)

		if length == 0 || length > maxQuestionLen || !IsValidTopic(request.Topic) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Please enter a valid question and topic."})
			return
		}

		if !aiLimiter.Allow(username) {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "Please wait a few seconds before asking again."})
			return
		}

		slides := SlidesForTopic(request.Topic)

		answer, err := AskGemini(tutorPrompt(request.Topic, nil, slides), request.Question)
		if err != nil {
			log.Println("private tutor error:", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Sorry, the tutor couldn't answer right now."})
			return
		}

		answer, sources := ResolveCitations(answer, slides)

		c.JSON(http.StatusOK, AIChatMessage{
			MessageType: "ai_answer",
			Username:    username,
			Topic:       request.Topic,
			Text:        answer,
			Sources:     sources,
		})
	}
}
