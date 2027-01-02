package mercedes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"uuid"

	"github.com/coder/websocket"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/vehicle/mercedes/pb"
	"google.golang.org/protobuf/proto"
)

const (
	// vehicles of an account are polled in a row and share one connection
	pushInterval = 10 * time.Second

	// the full update exceeds the default limit and grows with the number of vehicles
	pushReadLimit = 8 << 20

	// six full UTC hours without handshake reset the limit, rejected handshakes count as well
	pushPauseHours = 6
)

// errPushLimit is returned when the push api rejects the handshake because the account
// connected in too many different hours
var errPushLimit = errors.New("push: rate limited")

// pushPauseUntil returns the end of the pause that starts at the next full UTC hour
func pushPauseUntil(t time.Time) time.Time {
	return t.Truncate(time.Hour).Add((pushPauseHours + 1) * time.Hour)
}

// pausedUpdates returns the push updates unless the push api is paused after a rejected handshake
func (v *Identity) pausedUpdates() (map[string]*pb.VehicleStatusUpdate, error) {
	if now := v.clock.Now(); now.Before(v.pushPaused) {
		return nil, fmt.Errorf("%w, paused until %s", errPushLimit, v.pushPaused.Local().Format(time.DateTime))
	}

	res, err := v.pushG()

	switch {
	case errors.Is(err, errPushLimit):
		v.pushPaused = pushPauseUntil(v.clock.Now())
		settings.SetTime(v.pushPauseKey(), v.pushPaused)
	case err == nil && !v.pushPaused.IsZero():
		v.pushPaused = time.Time{}
		if err := settings.Delete(v.pushPauseKey()); err != nil {
			v.log.ERROR.Printf("push pause: %v", err)
		}
	}

	return res, err
}

// pushHeaders returns the handshake headers of the push api
func pushHeaders(token, region string) http.Header {
	// the push api expects the bare access token without Bearer prefix
	headers := http.Header{"Authorization": {token}}
	for k, val := range mbheaders(false, region) {
		headers.Set(k, val)
	}

	// a known session only gets changes instead of the full update
	session := strings.ToUpper(uuid.New().String())
	headers.Set("X-Sessionid", session)
	headers.Set("App-Session-Id", session)
	headers.Set("Output-Format", "PROTO")

	// the app uses a different user agent for the push api
	switch region {
	case "EMEA":
		headers.Set("User-Agent", PushUserAgentEMEA)
	case "NORAM":
		headers.Set("User-Agent", fmt.Sprintf(PushUserAgentNORAM, RisApplicationVersionNORAM, RisOsName, RisOsVersion, RisSdkVersionNORAM))
	}

	return headers
}

// pushUpdates returns the full update of all vehicles of the account from the push api
func (v *Identity) pushUpdates() (map[string]*pb.VehicleStatusUpdate, error) {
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
func pushUpdates(ctx context.Context, log *util.Logger, client *http.Client, uri string, headers http.Header) (map[string]*pb.VehicleStatusUpdate, error) {
	conn, resp, err := websocket.Dial(ctx, uri, &websocket.DialOptions{HTTPClient: client, HTTPHeader: headers})
	if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
		return nil, errPushLimit
	}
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

		var msg pb.PushMessage
		if err := proto.Unmarshal(data, &msg); err != nil {
			return nil, fmt.Errorf("push decode: %w", err)
		}

		updates := msg.GetVehicleStatusUpdates()
		if updates == nil {
			continue
		}

		// the update is complete, a failed ack only means the server may resend it
		ack, err := proto.Marshal(&pb.ClientMessage{
			AcknowledgeVehicleStatusUpdates: &pb.AcknowledgeVehicleStatusUpdates{SequenceNumber: updates.GetSequenceNumber()},
		})
		if err == nil {
			err = conn.Write(ctx, websocket.MessageBinary, ack)
		}
		if err != nil {
			log.DEBUG.Printf("push ack: %v", err)
		}

		return updates.GetVehicleStatusUpdates(), nil
	}
}
