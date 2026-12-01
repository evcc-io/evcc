package ocpp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMessageLog(t *testing.T) {
	l := newMessageLog()

	l.add("send", "st-1", []byte(`[2,"1","Reset",{"type":"Soft"}]`))
	l.add("recv", "st-1", []byte(`[3,"1",{"status":"Accepted"}]`))
	l.add("recv", "st-2", []byte(`[2,"2","Heartbeat",{}]`))

	msgs := l.get("st-1")
	require.Len(t, msgs, 2)
	assert.Equal(t, "send", msgs[0].Direction)
	assert.Equal(t, `[2,"1","Reset",{"type":"Soft"}]`, msgs[0].Frame)
	assert.Equal(t, "recv", msgs[1].Direction)
	assert.Len(t, l.get("st-2"), 1)
	assert.Empty(t, l.get("unknown"))

	// bounded per station
	for i := range messageLogSize + 10 {
		l.add("recv", "st-3", fmt.Appendf(nil, `[2,"%d","Heartbeat",{}]`, i))
	}
	msgs = l.get("st-3")
	require.Len(t, msgs, messageLogSize)
	assert.Equal(t, `[2,"10","Heartbeat",{}]`, msgs[0].Frame)

	// bounded number of stations, the least recently active station is dropped
	l.add("recv", "st-1", []byte(`[]`))
	for i := range messageLogStations {
		l.add("recv", fmt.Sprintf("extra-%d", i), []byte(`[]`))
	}
	assert.Len(t, l.stations, messageLogStations)
	assert.Empty(t, l.get("st-1"))
	assert.Len(t, l.get(fmt.Sprintf("extra-%d", messageLogStations-1)), 1)
}

func TestMessageLogBytes(t *testing.T) {
	l := newMessageLog()

	large := `[2,"1","DataTransfer",{"data":"` + strings.Repeat("x", 2*messageLogFrame) + `"}]`
	for range messageLogBytes/messageLogFrame + 5 {
		l.add("recv", "st", []byte(large))
	}

	msgs := l.get("st")
	require.NotEmpty(t, msgs)
	total := 0
	for _, m := range msgs {
		assert.LessOrEqual(t, len(m.Frame), messageLogFrame+len("…"))
		total += len(m.Frame)
	}
	assert.LessOrEqual(t, total, messageLogBytes)
}

func TestMessageLogRedactsAuthorizationKey(t *testing.T) {
	l := newMessageLog()

	l.add("send", "st", []byte(`[2,"1","ChangeConfiguration",{"key":"AuthorizationKey","value":"secret"}]`))
	l.add("recv", "st", []byte(`[3,"2",{"configurationKey":[{"key":"AuthorizationKey","readonly":false,"value":"secret"},{"key":"HeartbeatInterval","value":"60"}]}]`))
	l.add("send", "st", []byte(`[2,"3","ChangeConfiguration",{ "key" : "AuthorizationKey", "value" : "sec\"ret" }]`))
	l.add("send", "st", []byte(`[2,"4","ChangeConfiguration",{"value":"secret","key":"AuthorizationKey"}]`))

	for _, m := range l.get("st") {
		assert.NotContains(t, m.Frame, "secret")
		assert.NotContains(t, m.Frame, "ret")
		assert.Contains(t, m.Frame, `"AuthorizationKey"`)
	}
	assert.Contains(t, l.get("st")[1].Frame, `"value":"60"`)
}

func TestMessageLogNil(t *testing.T) {
	var l *messageLog
	l.add("send", "st", []byte(`[]`))
	assert.Nil(t, l.get("st"))
}
