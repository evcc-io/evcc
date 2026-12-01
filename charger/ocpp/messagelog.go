package ocpp

import (
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	directionSend = "send"
	directionRecv = "recv"

	messageLogSize     = 200       // messages kept per station
	messageLogBytes    = 512 << 10 // frame bytes kept per station
	messageLogFrame    = 32 << 10  // longer frames are truncated
	messageLogStations = 32        // bounds memory against arbitrary connecting station ids
)

// authKeyRe matches the AuthorizationKey value in either field order, allowing JSON whitespace
var authKeyRe = []*regexp.Regexp{
	regexp.MustCompile(`("key"\s*:\s*"AuthorizationKey"[^{}]*?"value"\s*:\s*")(?:[^"\\]|\\.)*(")`),
	regexp.MustCompile(`("value"\s*:\s*")(?:[^"\\]|\\.)*("[^{}]*?"key"\s*:\s*"AuthorizationKey")`),
}

// Message is a raw OCPP frame exchanged with a station
type Message struct {
	Time      time.Time `json:"time"`
	Direction string    `json:"direction"` // send or recv
	Frame     string    `json:"frame"`
}

// messages records the latest OCPP frames per station at transport level, independent of the log level
var messages = newMessageLog()

type stationLog struct {
	msgs    []Message
	bytes   int
	updated time.Time
}

// messageLog records the latest OCPP frames per station
type messageLog struct {
	mu       sync.Mutex
	stations map[string]*stationLog
}

func newMessageLog() *messageLog {
	return &messageLog{stations: make(map[string]*stationLog)}
}

func redact(frame string) string {
	for _, re := range authKeyRe {
		frame = re.ReplaceAllString(frame, "${1}***${2}")
	}
	return frame
}

// add records a frame sent to or received from a station
func (l *messageLog) add(direction, id string, data []byte) {
	if l == nil {
		return
	}

	// redact before truncating, a cut value would no longer match
	frame := redact(strings.TrimSpace(string(data)))
	if len(frame) > messageLogFrame {
		frame = frame[:messageLogFrame] + "…"
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()

	st, ok := l.stations[id]
	if !ok {
		if len(l.stations) >= messageLogStations {
			l.evict()
		}
		st = new(stationLog)
		l.stations[id] = st
	}

	st.msgs = append(st.msgs, Message{Time: now, Direction: direction, Frame: frame})
	st.bytes += len(frame)
	st.updated = now

	for len(st.msgs) > messageLogSize || st.bytes > messageLogBytes && len(st.msgs) > 1 {
		st.bytes -= len(st.msgs[0].Frame)
		st.msgs = st.msgs[1:]
	}
}

// evict drops the least recently active station. Must be called with l.mu held.
func (l *messageLog) evict() {
	var oldest string
	for id, st := range l.stations {
		if oldest == "" || st.updated.Before(l.stations[oldest].updated) {
			oldest = id
		}
	}
	delete(l.stations, oldest)
}

// get returns a copy of the recorded messages of a station, oldest first
func (l *messageLog) get(id string) []Message {
	if l == nil {
		return nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	st, ok := l.stations[id]
	if !ok {
		return []Message{}
	}
	return append([]Message{}, st.msgs...)
}
