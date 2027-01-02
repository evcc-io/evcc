package messenger

import (
	"context"
	"errors"
	"strings"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/gregdel/pushover"
)

func init() {
	registry.AddCtx("pushover", NewPushOverFromConfig)
}

// PushOver implements the pushover messenger
type PushOver struct {
	log        *util.Logger
	app        *pushover.Pushover
	device     string
	recipients []string
	link       string
	linkTitle  string
}

// NewPushOverFromConfig creates new pushover messenger
func NewPushOverFromConfig(ctx context.Context, other map[string]any) (api.Messenger, error) {
	var cc struct {
		App        string
		Recipients []string
		Devices    []string
		Link       string
		LinkTitle  string
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.App == "" {
		return nil, errors.New("missing app name")
	}

	if cc.LinkTitle != "" && cc.Link == "" {
		return nil, errors.New("link title requires link")
	}

	m := &PushOver{
		log:        util.LoggerFromContext(ctx, "pushover").Redact(cc.App),
		app:        pushover.New(cc.App),
		device:     strings.Join(cc.Devices, ","),
		recipients: cc.Recipients,
		link:       cc.Link,
		linkTitle:  cc.LinkTitle,
	}

	m.log.Redact(cc.Recipients...)

	return m, nil
}

// Send sends to all receivers
func (m *PushOver) Send(title, msg string) {
	message := pushover.NewMessageWithTitle(msg, title)
	message.DeviceName = m.device
	message.URL = m.link
	message.URLTitle = m.linkTitle

	for _, id := range m.recipients {
		go func(id string) {
			m.log.DEBUG.Printf("sending to %s", id)

			recipient := pushover.NewRecipient(id)
			if _, err := m.app.SendMessage(message, recipient); err != nil {
				m.log.ERROR.Print(err)
			}
		}(id)
	}
}
