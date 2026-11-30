package main

import (
	"encoding/json"
	"log"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

const (
	writeWait      = 10 * time.Second    // max time to write one message
	pongWait       = 60 * time.Second    // drop clients that stop answering pings
	pingPeriod     = (pongWait * 9) / 10 // how often we ping (heartbeat)
	maxMessageSize = 4096
)

var colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type Client struct { // one open WebSocket connection (one browser tab)
	Conn     *websocket.Conn
	Username string
	Role     string
	SocketID string
	Send     chan []byte // outgoing messages wait here for WritePump
}

func (c *Client) Enqueue(payload []byte) { // queues a message without blocking
	select {
	case c.Send <- payload:
	default:
	}
}

func (c *Client) SendJSON(msg any) {
	if payload, err := json.Marshal(msg); err == nil {
		c.Enqueue(payload)
	}
}

func (c *Client) ReadPump(hub *Hub) { // reads messages from this browser and acts on them
	defer func() {
		hub.Unregister(c.SocketID)
		c.Conn.Close()
	}()

	c.Conn.SetReadLimit(maxMessageSize)
	c.Conn.SetReadDeadline(time.Now().Add(pongWait))
	c.Conn.SetPongHandler(func(string) error {
		c.Conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	for {
		_, data, err := c.Conn.ReadMessage()
		if err != nil {
			return
		}
		var msg IncomingMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}

		switch msg.MessageType {
		case "cursor":
			if !onBoard(msg.X, msg.Y) {
				continue
			}
			hub.Broadcast(CursorMessage{
				MessageType: "cursor",
				Username:    c.Username, // from the server, never the client
				Role:        c.Role,
				X:           msg.X,
				Y:           msg.Y,
			}, c.SocketID)

		case "drawing":
			if !hub.CanEditBoard(c) {
				c.SendJSON(NoticeMessage{
					MessageType: "notice",
					Text:        "Only the TA or an admitted student can draw on the board.",
				})
				continue
			}
			if !onBoard(msg.StartX, msg.StartY) || !onBoard(msg.EndX, msg.EndY) ||
				!colorPattern.MatchString(msg.Color) {
				continue
			}
			stroke := DrawingMessage{
				MessageType: "drawing",
				Username:    c.Username,
				StartX:      msg.StartX,
				StartY:      msg.StartY,
				EndX:        msg.EndX,
				EndY:        msg.EndY,
				Color:       msg.Color,
			}
			hub.AddStroke(stroke)
			hub.Broadcast(stroke, c.SocketID)

		case "text":
			if !hub.CanEditBoard(c) {
				c.SendJSON(NoticeMessage{
					MessageType: "notice",
					Text:        "Only the TA or an admitted student can place text on the board.",
				})
				continue
			}
			content := strings.TrimSpace(msg.Text)
			length := utf8.RuneCountInString(content)
			if !onBoard(msg.X, msg.Y) || length == 0 || length > 200 ||
				msg.Size < 12 || msg.Size > 64 || !colorPattern.MatchString(msg.Color) {
				continue
			}
			text := TextMessage{
				MessageType: "text",
				Username:    c.Username, // from the JWT, never the client
				X:           msg.X,
				Y:           msg.Y,
				Text:        content,
				Color:       msg.Color,
				Size:        msg.Size,
			}
			hub.AddText(text)
			hub.Broadcast(text, c.SocketID)

		case "erase":
			if !hub.CanEditBoard(c) {
				continue
			}
			if !onBoard(msg.X, msg.Y) || msg.Radius < 5 || msg.Radius > 60 {
				continue
			}
			hub.EraseNear(msg.X, msg.Y, msg.Radius)
			hub.Broadcast(EraseMessage{
				MessageType: "erase",
				Username:    c.Username,
				X:           msg.X,
				Y:           msg.Y,
				Radius:      msg.Radius,
			}, c.SocketID)

		case "clear_board":
			if c.Role != "TA" {
				continue
			}
			hub.ClearBoard()
			hub.Broadcast(ClearBoardMessage{
				MessageType: "clear_board",
				Username:    c.Username,
			}, "")

		case "join_queue":
			q := strings.TrimSpace(msg.Question)
			if utf8.RuneCountInString(q) == 0 {
				q = "Needs help with office hours problem"
			}
			if utf8.RuneCountInString(q) > 240 {
				q = string([]rune(q)[:240])
			}
			hub.JoinOrUpdateQueue(c.Username, q)

		case "admit_student":
			if c.Role != "TA" {
				continue
			}
			target := strings.TrimSpace(msg.TargetUser)
			if target != "" {
				hub.AdmitStudent(target)
			}

		case "resolve_student":
			if c.Role != "TA" {
				continue
			}
			target := strings.TrimSpace(msg.TargetUser)
			hub.ResolveStudent(target)

		case "chat":
			content := strings.TrimSpace(msg.Text)
			length := utf8.RuneCountInString(content)
			if length == 0 || length > 400 {
				continue
			}
			hub.Broadcast(ChatMessage{
				MessageType: "chat",
				Username:    c.Username,
				Role:        c.Role,
				Text:        content,
				Timestamp:   time.Now().Format("15:04"),
			}, "")

		case "ai_question": // Objective 4: AI tutor
			question := strings.TrimSpace(msg.Text)
			length := utf8.RuneCountInString(question)
			if length == 0 || length > maxQuestionLen || !IsValidTopic(msg.Topic) {
				continue
			}
			if !aiLimiter.Allow(c.Username) {
				hub.SendTo(c.SocketID, AIChatMessage{MessageType: "ai_answer", Username: c.Username, Topic: msg.Topic,
					Text: "Please wait a few seconds before asking again.", IsError: true})
				continue
			}
			hub.AddAIChat(AIChatMessage{MessageType: "ai_question", Username: c.Username, Topic: msg.Topic, Text: question})
			go askTutor(hub, c.Username, msg.Topic, question) // in the background, so this user can keep drawing
		}
	}
}

func (c *Client) WritePump() { // the only goroutine that writes to this connection
	ticker := time.NewTicker(pingPeriod) // it sends queued messages and a ping every pingPeriod
	defer func() {
		ticker.Stop()
		c.Conn.Close()
	}()
	for {
		select {
		case payload, ok := <-c.Send:
			c.Conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok { // hub closed the channel
				c.Conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.Conn.WriteMessage(websocket.TextMessage, payload); err != nil {
				return
			}
		case <-ticker.C:
			c.Conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.Conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func onBoard(x, y float64) bool {
	return x >= 0 && x <= BoardWidth && y >= 0 && y <= BoardHeight
}

func askTutor(hub *Hub, username, topic, question string) { // asks Gemini and shares the answer with the whole board
	slides := SlidesForTopic(topic)
	answer, err := AskGemini(tutorPrompt(topic, hub.BoardTexts(), slides), question)
	answer, sources := ResolveCitations(answer, slides) // [S3] -> "(Cookies, slide 7: ...)" plus links
	reply := AIChatMessage{MessageType: "ai_answer", Username: username, Topic: topic, Text: answer, Sources: sources}
	if err != nil {
		log.Println("tutor error:", err)
		reply.Text = "Sorry, the tutor couldn't answer: " + err.Error()
		reply.IsError = true
	}
	hub.AddAIChat(reply)
}
