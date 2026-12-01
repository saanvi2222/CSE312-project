package main

import (
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const syllabusURL = "https://cse312.com"

const SyllabusTopic = "Syllabus" // questions about grading, exams, deadlines and course policies

var Topics = []string{ //the topics students can pick on the board, from the cse312.com topic list
	SyllabusTopic,
	"HTTP and sockets",
	"Forms and databases",
	"Cookies",
	"Docker",
	"Concurrency",
	"Authentication",
	"XSRF and CORS",
	"OAuth",
	"File uploads",
	"Video streaming",
	"WebSockets",
	"WebRTC",
	"Deployment",
	"JWTs",
	"DoS attacks",
	"Encryption and TLS",
}

var SyllabusText string // filled once at startup by LoadSyllabus

var (
	scriptOrStyle = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	htmlTag       = regexp.MustCompile(`<[^>]+>`)
	extraSpace    = regexp.MustCompile(`\s+`)
)

func LoadSyllabus() { //downloads cse312.com and keeps its text, so the AI can answer from it
	client := http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(syllabusURL)
	if err != nil {
		log.Println("could not fetch syllabus, using topics list only:", err)
		SyllabusText = "Course topics: " + strings.Join(Topics, ", ")
		return
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20)) // read at most 1 MB
	if err != nil || resp.StatusCode != http.StatusOK {
		log.Println("could not read syllabus, using topics list only")
		SyllabusText = "Course topics: " + strings.Join(Topics, ", ")
		return
	}

	text := scriptOrStyle.ReplaceAllString(string(body), " ") // drop scripts and styles
	text = htmlTag.ReplaceAllString(text, " ")                // drop the remaining tags
	text = extraSpace.ReplaceAllString(text, " ")             // collapse whitespace
	if len(text) > 20000 {
		text = text[:20000] // keep the prompt small
	}
	SyllabusText = strings.TrimSpace(text)
	log.Printf("loaded syllabus from %s (%d characters)", syllabusURL, len(SyllabusText))
}

func IsValidTopic(topic string) bool { //only topics from our list are accepted
	for _, t := range Topics {
		if t == topic {
			return true
		}
	}
	return false
}
