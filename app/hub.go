package main

import (
	"encoding/json"
	"math"
	"sort"
	"sync"
	"unicode/utf8"
)

const (
	BoardWidth  = 1600
	BoardHeight = 900
	MaxStrokes  = 50000 // cap the history
	MaxTexts    = 2000  // cap the number of text boxes
	MaxQueue    = 50
	MaxAIChat   = 50 // keep the last 50 tutor questions and answers
	MaxChats    = 200
)

type Hub struct {
	Mu       sync.RWMutex
	Clients  map[string]*Client // unique socket id
	Strokes  []DrawingMessage
	Texts    []TextMessage // every piece of text on the board
	Queue    []QueueEntry
	Admitted string          // username of student currently admitted to draw
	AIChat   []AIChatMessage // recent AI tutor questions and answers
	Chats    []ChatMessage
}

func NewHub() *Hub {
	return &Hub{
		Clients: make(map[string]*Client),
		Queue:   []QueueEntry{},
	}
}

func (h *Hub) CanEditBoard(client *Client) bool {
	if client.Role == "TA" {
		return true
	}
	h.Mu.RLock()
	defer h.Mu.RUnlock()
	return h.Admitted != "" && h.Admitted == client.Username
}

func (h *Hub) Register(client *Client) {
	h.Mu.Lock()
	h.Clients[client.SocketID] = client
	history := make([]DrawingMessage, len(h.Strokes))
	copy(history, h.Strokes)
	texts := make([]TextMessage, len(h.Texts))
	copy(texts, h.Texts)
	admitted := h.Admitted
	aiChat := make([]AIChatMessage, len(h.AIChat))
	copy(aiChat, h.AIChat)
	chats := make([]ChatMessage, len(h.Chats))
	copy(chats, h.Chats)
	h.Mu.Unlock()

	client.SendJSON(WelcomeMessage{
		MessageType: "welcome",
		Username:    client.Username,
		Role:        client.Role,
		Admitted:    admitted,
	})
	client.SendJSON(InitStrokesMessage{
		MessageType: "init_strokes",
		Strokes:     history,
		Texts:       texts,
		AIChat:      aiChat,
		Chats:       chats,
		Topics:      Topics,
	})
	h.BroadcastActiveUsers()
	h.BroadcastQueueState()
}

func (h *Hub) Unregister(socketID string) {
	var leftUsername string
	var queueChanged bool

	h.Mu.Lock()
	client, exists := h.Clients[socketID]
	if exists {
		leftUsername = client.Username
		delete(h.Clients, socketID)
		close(client.Send)

		// If this client has no other active sockets, clean up queue/admitted state
		stillConnected := false
		for _, c := range h.Clients {
			if c.Username == leftUsername {
				stillConnected = true
				break
			}
		}
		if !stillConnected {
			filtered := h.Queue[:0]
			for _, q := range h.Queue {
				if q.Username != leftUsername {
					filtered = append(filtered, q)
				} else {
					queueChanged = true
				}
			}
			h.Queue = filtered
			if h.Admitted == leftUsername {
				h.Admitted = ""
				queueChanged = true
			}
		}
	}
	h.Mu.Unlock()

	if exists {
		h.Broadcast(UserLeftMessage{MessageType: "user_left", Username: leftUsername}, "")
		h.BroadcastActiveUsers()
		if queueChanged {
			h.BroadcastQueueState()
		}
	}
}

func (h *Hub) Broadcast(msg any, exceptID string) {
	payload, err := json.Marshal(msg)
	if err != nil {
		return
	}
	h.Mu.RLock()
	defer h.Mu.RUnlock()
	for id, client := range h.Clients {
		if id != exceptID {
			client.Enqueue(payload)
		}
	}
}

func (h *Hub) AddStroke(stroke DrawingMessage) {
	h.Mu.Lock()
	if len(h.Strokes) < MaxStrokes {
		h.Strokes = append(h.Strokes, stroke)
	}
	h.Mu.Unlock()
}

func (h *Hub) EraseNear(x, y, radius float64) {
	h.Mu.Lock()
	kept := h.Strokes[:0]
	for _, s := range h.Strokes {
		if distanceToSegment(x, y, s.StartX, s.StartY, s.EndX, s.EndY) > radius {
			kept = append(kept, s)
		}
	}
	h.Strokes = kept

	keptTexts := h.Texts[:0]
	for _, t := range h.Texts {
		if !textNear(t, x, y, radius) {
			keptTexts = append(keptTexts, t)
		}
	}
	h.Texts = keptTexts
	h.Mu.Unlock()
}

func (h *Hub) AddText(text TextMessage) {
	h.Mu.Lock()
	if len(h.Texts) < MaxTexts {
		h.Texts = append(h.Texts, text)
	}
	h.Mu.Unlock()
}

func (h *Hub) ClearBoard() {
	h.Mu.Lock()
	h.Strokes = nil
	h.Texts = nil
	h.Mu.Unlock()
}

func (h *Hub) JoinOrUpdateQueue(username, question string) {
	h.Mu.Lock()
	for i, q := range h.Queue {
		if q.Username == username {
			h.Queue[i].Question = question
			h.Mu.Unlock()
			h.BroadcastQueueState()
			return
		}
	}
	if len(h.Queue) < MaxQueue {
		h.Queue = append(h.Queue, QueueEntry{
			Username: username,
			Question: question,
		})
	}
	h.Mu.Unlock()
	h.BroadcastQueueState()
}

func (h *Hub) AdmitStudent(targetUsername string) {
	h.Mu.Lock()
	h.Admitted = targetUsername
	h.Mu.Unlock()
	h.BroadcastQueueState()
}

func (h *Hub) ResolveStudent(targetUsername string) {
	h.Mu.Lock()
	if targetUsername != "" {
		filtered := h.Queue[:0]
		for _, q := range h.Queue {
			if q.Username != targetUsername {
				filtered = append(filtered, q)
			}
		}
		h.Queue = filtered
		if h.Admitted == targetUsername {
			h.Admitted = ""
		}
	} else if h.Admitted != "" {
		current := h.Admitted
		filtered := h.Queue[:0]
		for _, q := range h.Queue {
			if q.Username != current {
				filtered = append(filtered, q)
			}
		}
		h.Queue = filtered
		h.Admitted = ""
	}
	h.Mu.Unlock()
	h.BroadcastQueueState()
}

func (h *Hub) BroadcastQueueState() {
	h.Mu.RLock()
	qCopy := make([]QueueEntry, len(h.Queue))
	copy(qCopy, h.Queue)
	admitted := h.Admitted
	h.Mu.RUnlock()

	h.Broadcast(QueueStateMessage{
		MessageType: "queue_state",
		Queue:       qCopy,
		Admitted:    admitted,
	}, "")
}

func (h *Hub) AddAIChat(msg AIChatMessage) { // saves a tutor message and sends it to everyone on the board
	h.Mu.Lock()
	h.AIChat = append(h.AIChat, msg)
	if len(h.AIChat) > MaxAIChat {
		h.AIChat = h.AIChat[len(h.AIChat)-MaxAIChat:] // drop the oldest
	}
	h.Mu.Unlock()
	h.Broadcast(msg, "")
}

func (h *Hub) AddChat(msg ChatMessage) {
	h.Mu.Lock()
	h.Chats = append(h.Chats, msg)
	if len(h.Chats) > MaxChats {
		h.Chats = h.Chats[len(h.Chats)-MaxChats:]
	}
	h.Mu.Unlock()
	h.Broadcast(msg, "")
}

func (h *Hub) SendTo(socketID string, msg any) { // sends to one client, only if it is still connected
	payload, err := json.Marshal(msg)
	if err != nil {
		return
	}
	h.Mu.RLock()
	defer h.Mu.RUnlock()
	if client, ok := h.Clients[socketID]; ok {
		client.Enqueue(payload)
	}
}

func (h *Hub) BoardTexts() []string { // the words currently on the board, so the tutor knows what the group is working on
	h.Mu.RLock()
	defer h.Mu.RUnlock()
	texts := []string{}
	for i := len(h.Texts) - 1; i >= 0 && len(texts) < 30; i-- { // the 30 most recent
		texts = append(texts, h.Texts[i].Text)
	}
	return texts
}

func textNear(t TextMessage, x, y, radius float64) bool {
	width := float64(utf8.RuneCountInString(t.Text)) * t.Size * 0.6
	closestX := math.Max(t.X, math.Min(x, t.X+width))
	closestY := math.Max(t.Y, math.Min(y, t.Y+t.Size))
	return math.Hypot(x-closestX, y-closestY) <= radius
}

func distanceToSegment(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	lengthSq := dx*dx + dy*dy
	t := 0.0
	if lengthSq > 0 {
		t = ((px-ax)*dx + (py-ay)*dy) / lengthSq
		t = math.Max(0, math.Min(1, t))
	}
	cx, cy := ax+t*dx, ay+t*dy
	return math.Hypot(px-cx, py-cy)
}

func (h *Hub) BroadcastActiveUsers() {
	h.Mu.RLock()

	seen := make(map[string]bool)
	users := []ActiveUser{}

	for _, client := range h.Clients {
		if !seen[client.Username] {
			seen[client.Username] = true

			users = append(users, ActiveUser{
				Username: client.Username,
				Role:     client.Role,
			})
		}
	}

	h.Mu.RUnlock()

	sort.Slice(users, func(i, j int) bool {
		return users[i].Username < users[j].Username
	})

	h.Broadcast(ActiveUsersMessage{
		MessageType: "active_users_list",
		Users:       users,
	}, "")
}
