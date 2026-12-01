package main

type IncomingMessage struct { // anything a browser sends us
	MessageType string  `json:"messageType"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	StartX      float64 `json:"startX"`
	StartY      float64 `json:"startY"`
	EndX        float64 `json:"endX"`
	EndY        float64 `json:"endY"`
	Color       string  `json:"color"`
	Radius      float64 `json:"radius"`
	Text        string  `json:"text"`
	Size        float64 `json:"size"`
	Question    string  `json:"question"`
	TargetUser  string  `json:"targetUser"`
	Topic       string  `json:"topic"`
}

type WelcomeMessage struct { // tells a new client what name and role the server gave it
	MessageType string `json:"messageType"`
	Username    string `json:"username"`
	Role        string `json:"role"`
	Admitted    string `json:"admitted"`
}

type CursorMessage struct { // one user's mouse position, sent to everyone else
	MessageType string  `json:"messageType"`
	Username    string  `json:"username"`
	Role        string  `json:"role"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
}

type DrawingMessage struct {
	MessageType string  `json:"messageType"`
	Username    string  `json:"username"`
	StartX      float64 `json:"startX"`
	StartY      float64 `json:"startY"`
	EndX        float64 `json:"endX"`
	EndY        float64 `json:"endY"`
	Color       string  `json:"color"`
}

type InitStrokesMessage struct { // sends the whole board to someone who just joined
	MessageType string           `json:"messageType"`
	Strokes     []DrawingMessage `json:"strokes"`
	Texts       []TextMessage    `json:"texts"`
	AIChat      []AIChatMessage  `json:"aiChat"`
	Chats       []ChatMessage    `json:"chats"`
	Topics      []string         `json:"topics"`
}

type ActiveUser struct {
	Username string `json:"username"`
	Role     string `json:"role"`
}

type ActiveUsersMessage struct {
	MessageType string       `json:"messageType"`
	Users       []ActiveUser `json:"users"`
}

type UserLeftMessage struct { // tells everyone to remove a user's cursor
	MessageType string `json:"messageType"`
	Username    string `json:"username"`
}

type EraseMessage struct { // removes every segment within Radius of (X, Y)
	MessageType string  `json:"messageType"`
	Username    string  `json:"username"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	Radius      float64 `json:"radius"`
}

type TextMessage struct { // a piece of text placed on the board; (X, Y) is its top-left corner
	MessageType string  `json:"messageType"`
	Username    string  `json:"username"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	Text        string  `json:"text"`
	Color       string  `json:"color"`
	Size        float64 `json:"size"`
}

type ClearBoardMessage struct {
	MessageType string `json:"messageType"`
	Username    string `json:"username"`
}

type ChatMessage struct {
	MessageType string `json:"messageType"`
	Username    string `json:"username"`
	Role        string `json:"role"`
	Text        string `json:"text"`
	Timestamp   string `json:"timestamp"`
}

type QueueEntry struct {
	Username string `json:"username"`
	Question string `json:"question"`
}

type QueueStateMessage struct {
	MessageType string       `json:"messageType"`
	Queue       []QueueEntry `json:"queue"`
	Admitted    string       `json:"admitted"`
}

type NoticeMessage struct {
	MessageType string `json:"messageType"`
	Text        string `json:"text"`
}

type AIChatMessage struct { // a question to the AI tutor ("ai_question") or its answer ("ai_answer"); everyone on the board sees both
	MessageType string     `json:"messageType"`
	Username    string     `json:"username"` // who asked
	Topic       string     `json:"topic"`
	Text        string     `json:"text"`
	IsError     bool       `json:"isError,omitempty"`
	Sources     []SlideRef `json:"sources,omitempty"` // slides the tutor cited, with links
}

type InitChatMessage struct {
	MessageType string        `json:"messageType"`
	Messages    []ChatMessage `json:"messages"`
}
