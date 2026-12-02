package mercedes

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	protos "github.com/evcc-io/evcc/vehicle/mercedes/pb"
	"google.golang.org/protobuf/proto"
)

const (
	// vehicles of an account are polled in a row and share one connection
	pushInterval = 10 * time.Second

	// from sdk version 4.5.0 the push api sends a format the generated protobuf does not know
	pushSdkVersion = "4.4.2"

	// the full update exceeds the default limit and grows with the number of vehicles
	pushReadLimit = 8 << 20
)

// pushHeaders returns the handshake headers of the push api
func pushHeaders(token, region string) http.Header {
	// the push api expects the bare access token without Bearer prefix
	headers := http.Header{"Authorization": {token}}
	for k, val := range mbheaders(false, region) {
		headers.Set(k, val)
	}
	headers.Set("Ris-Sdk-Version", pushSdkVersion)

	return headers
}

// pushUpdates returns the full update of all vehicles of the account from the push api
func (v *Identity) pushUpdates() (map[string]*protos.VEPUpdate, error) {
	token, err := v.Token()
	if err != nil {
		return nil, fmt.Errorf("push token: %w", err)
	}

	headers := pushHeaders(token.AccessToken, v.region)

	uri := "wss://websocket." + strings.TrimPrefix(getWidgetUri(v.region), "https://widget.") + "/v2/ws"

	ctx, cancel := context.WithTimeout(context.Background(), request.Timeout)
	defer cancel()

	return pushUpdates(ctx, v.log, request.NewClient(v.log), uri, headers)
}

// pushUpdates reads the full update that the push api sends after connecting
func pushUpdates(ctx context.Context, log *util.Logger, client *http.Client, uri string, headers http.Header) (map[string]*protos.VEPUpdate, error) {
	conn, _, err := websocket.Dial(ctx, uri, &websocket.DialOptions{HTTPClient: client, HTTPHeader: headers})
	if err != nil {
		return nil, fmt.Errorf("push connect: %w", err)
	}
	defer conn.CloseNow()

	conn.SetReadLimit(pushReadLimit)

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return nil, fmt.Errorf("push read: %w", err)
		}

		var msg protos.PushMessage
		if err := proto.Unmarshal(data, &msg); err != nil {
			return nil, fmt.Errorf("push decode: %w", err)
		}

		updates := msg.GetVepUpdates()
		if updates == nil {
			continue
		}

		// the update is complete, a failed ack only means the server may resend it
		ack, err := proto.Marshal(&protos.ClientMessage{
			Msg: &protos.ClientMessage_AcknowledgeVepUpdatesByVin{
				AcknowledgeVepUpdatesByVin: &protos.AcknowledgeVEPUpdatesByVIN{SequenceNumber: updates.GetSequenceNumber()},
			},
		})
		if err == nil {
			err = conn.Write(ctx, websocket.MessageBinary, ack)
		}
		if err != nil {
			log.DEBUG.Printf("push ack: %v", err)
		}

		return updates.GetUpdates(), nil
	}
}
