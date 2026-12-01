package main

import (
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const lectureBaseURL = "https://cse312.com/static_files/lectures/"

var TopicLectures = map[string][]string{ //which lecture folders on cse312.com cover each topic
	"HTTP and sockets":    {"1_0_TCPIP", "1_1_HTTP", "1_2_Encodings"},
	"Forms and databases": {"1_3_POST", "1_4_Databases", "1_5_API"},
	"Cookies":             {"1_6_Cookies"},
	"Docker":              {"1_7_Docker"},
	"Concurrency":         {"1_8_Concurrency", "1_9_Caching"},
	"Authentication":      {"2_4_Authentication", "2_5_Authentication_Tokens"},
	"XSRF and CORS":       {"2_7_XSRF", "2_8_XSRF"},
	"OAuth":               {"2_10_OAuth"},
	"File uploads":        {"3_1_multipart_files", "3_5_Buffers"},
	"Video streaming":     {"3_6_Video1", "3_6_Video2"},
	"WebSockets":          {"3_3_WebSocket_Handshake", "3_4_WebSocket_Frames", "3_5_WebSocket_Buffers", "3_6_WebSocket_Concurrency"},
	"WebRTC":              {"3_8_WebRTC_2"},
	"Deployment":          {"4_3_deployment"},
	"JWTs":                {"5_5_JWT"},
	"DoS attacks":         {}, // only a PDF on the site; the tutor uses the syllabus for this one
	"Encryption and TLS":  {"21_Encryption", "22_Encryption2"},
}

type Slide struct { // one slide from a lecture deck
	Lecture string // lecture name, e.g. "Cookies"
	Number  int    // 1 = first slide
	Title   string
	Text    string
	URL     string // link that opens this exact slide
}

type SlideRef struct { // a slide the tutor cited, sent to the browser as a link
	Label string `json:"label"`
	URL   string `json:"url"`
}

var (
	lecturesMu sync.RWMutex
	lectures   = map[string][]Slide{} // lecture folder -> its slides

	sectionOpen  = regexp.MustCompile(`(?is)<section\b([^>]*)>`)
	idAttr       = regexp.MustCompile(`(?i)\bid\s*=\s*"([^"]+)"`)
	headingTag   = regexp.MustCompile(`(?is)<h[12][^>]*>(.*?)</h[12]>`)
	pageTitleTag = regexp.MustCompile(`(?is)<title>(.*?)</title>`)
)

func LoadLectures() { //downloads every lecture deck in the background, so startup isn't slowed down
	go func() {
		var wg sync.WaitGroup
		for _, folders := range TopicLectures {
			for _, folder := range folders {
				wg.Add(1)
				go func(folder string) {
					defer wg.Done()
					slides, err := fetchLecture(folder)
					if err != nil {
						log.Printf("could not load lecture %s: %v", folder, err)
						return
					}
					lecturesMu.Lock()
					lectures[folder] = slides
					lecturesMu.Unlock()
				}(folder)
			}
		}
		wg.Wait()
		lecturesMu.RLock()
		total := 0
		for _, s := range lectures {
			total += len(s)
		}
		log.Printf("loaded %d lectures (%d slides) from cse312.com", len(lectures), total)
		lecturesMu.RUnlock()
	}()
}

func fetchLecture(folder string) ([]Slide, error) { //downloads one deck and splits it into slides
	deckURL := lectureBaseURL + folder + "/slides.html"
	client := http.Client{Timeout: 15 * time.Second}
	resp, err := client.Get(deckURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20)) // at most 5 MB
	if err != nil {
		return nil, err
	}
	return parseDeck(string(body), deckURL, folder), nil
}

func parseDeck(page, deckURL, folder string) []Slide { //splits a reveal.js page into slides
	page = scriptOrStyle.ReplaceAllString(page, " ") // scripts can contain "<section>" text that isn't a slide
	lectureName := folder
	if m := pageTitleTag.FindStringSubmatch(page); m != nil {
		lectureName = cleanText(m[1])
		lectureName = strings.TrimSpace(strings.TrimPrefix(lectureName, "CSE312 Lectures – "))
	}

	// each <section> is one slide; the text up to the next <section> belongs to it
	opens := sectionOpen.FindAllStringSubmatchIndex(page, -1)
	var slides []Slide
	for i, loc := range opens {
		end := len(page)
		if i+1 < len(opens) {
			end = opens[i+1][0]
		}
		chunk := page[loc[1]:end]
		text := cleanText(chunk)
		if text == "" {
			continue // empty wrapper section
		}
		title := ""
		if m := headingTag.FindStringSubmatch(chunk); m != nil {
			title = cleanText(m[1])
		}
		link := deckURL
		if m := idAttr.FindStringSubmatch(page[loc[2]:loc[3]]); m != nil {
			link = deckURL + "#/" + m[1] // reveal.js opens the slide with this id
		}
		if len(text) > 700 {
			text = text[:700] // keep each slide short in the prompt
		}
		slides = append(slides, Slide{Lecture: lectureName, Number: len(slides) + 1, Title: title, Text: text, URL: link})
	}

	if len(slides) == 0 { // page isn't split into sections: treat it as one big slide
		text := cleanText(page)
		if len(text) > 8000 {
			text = text[:8000]
		}
		slides = append(slides, Slide{Lecture: lectureName, Number: 1, Title: lectureName, Text: text, URL: deckURL})
	}
	return slides
}

func cleanText(s string) string { //HTML to plain text
	s = scriptOrStyle.ReplaceAllString(s, " ")
	s = htmlTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.TrimSpace(extraSpace.ReplaceAllString(s, " "))
}

func SlidesForTopic(topic string) []Slide { //the slides of every lecture that covers this topic, in order
	lecturesMu.RLock()
	defer lecturesMu.RUnlock()
	var result []Slide
	total := 0
	for _, folder := range TopicLectures[topic] {
		for _, s := range lectures[folder] {
			if total+len(s.Text) > 40000 { // keep the prompt a reasonable size
				return result
			}
			total += len(s.Text)
			result = append(result, s)
		}
	}
	return result
}

var (
	citation       = regexp.MustCompile(`\[S(\d+)\]`)
	spaceBeforeDot = regexp.MustCompile(`\s+([.,;:!?])`)
)

func ResolveCitations(answer string, slides []Slide) (string, []SlideRef) { //turns [S3] into "(Cookies, slide 7: Title)" and collects links
	var refs []SlideRef
	seen := map[int]bool{}
	text := citation.ReplaceAllStringFunc(answer, func(tag string) string {
		var n int
		fmt.Sscanf(tag, "[S%d]", &n)
		if n < 1 || n > len(slides) {
			return "" // the AI made up a label: drop it
		}
		s := slides[n-1]
		label := fmt.Sprintf("%s, slide %d", s.Lecture, s.Number)
		if s.Title != "" {
			label += ": " + s.Title
		}
		if !seen[n] {
			seen[n] = true
			refs = append(refs, SlideRef{Label: label, URL: s.URL})
		}
		return "(" + label + ")"
	})
	for _, r := range refs { // "[S3][S3]" should only show the reference once
		twice := "(" + r.Label + ")(" + r.Label + ")"
		for strings.Contains(text, twice) {
			text = strings.ReplaceAll(text, twice, "("+r.Label+")")
		}
	}
	text = spaceBeforeDot.ReplaceAllString(text, "$1") // tidy up after a dropped fake label
	return strings.TrimSpace(text), refs
}
