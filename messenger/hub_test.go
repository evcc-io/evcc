package messenger

import (
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/globalconfig"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/require"
)

type testMessenger chan string

func (m testMessenger) Send(title, msg string) { m <- msg }

func TestHubFollowsRegistry(t *testing.T) {
	hub, err := NewHub(globalconfig.MessagingEvents{"start": {Msg: "started"}}, nil)
	require.NoError(t, err)

	events := make(chan Event)
	done := make(chan struct{})
	go func() {
		hub.Run(events)
		close(done)
	}()

	// added after the hub started
	sent := make(testMessenger, 1)
	dev := config.NewStaticDevice[api.Messenger](config.Named{Name: "test"}, sent)
	require.NoError(t, config.Messengers().Add(dev))

	events <- Event{Event: "start"}
	require.Equal(t, "started", <-sent)

	require.NoError(t, config.Messengers().Delete("test"))

	events <- Event{Event: "start"}
	close(events)
	<-done

	require.Empty(t, sent)
}
