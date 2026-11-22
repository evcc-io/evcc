package messenger

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/api/globalconfig"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type message struct{ title, msg string }

type chanSender chan message

func (c chanSender) Send(title, msg string) {
	c <- message{title, msg}
}

// TestHubEventAttributes covers site-level events like the backup failure that carry their values as attributes
func TestHubEventAttributes(t *testing.T) {
	hub, err := NewHub(globalconfig.MessagingEvents{
		"backupfailed": {Title: "Backup failed", Msg: "The automatic backup failed: ${backupError}"},
	}, nil)
	require.NoError(t, err)

	sent := make(chanSender, 1)
	hub.Add(sent)

	events := make(chan Event, 1)
	go hub.Run(events)

	events <- Event{Event: "backupfailed", Attributes: map[string]any{"backupError": "write: permission denied"}}
	close(events)

	select {
	case m := <-sent:
		assert.Equal(t, "Backup failed", m.title)
		assert.Equal(t, "The automatic backup failed: write: permission denied", m.msg)
	case <-time.After(time.Second):
		t.Fatal("no message sent")
	}
}
