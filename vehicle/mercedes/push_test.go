package mercedes

import (
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/vehicle/mercedes/pb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

var update = &pb.VehicleStatusUpdate{FullUpdate: true, Odo: &pb.Int64Attribute{Value: 2188}}

func TestPushUpdates(t *testing.T) {
	acked := make(chan int64, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(acked)

		conn, err := websocket.Accept(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		defer conn.CloseNow()

		assert.Equal(t, "token", r.Header.Get("Authorization"))

		for _, msg := range []*pb.PushMessage{
			// any other message is empty in the reduced variant
			{},
			{VehicleStatusUpdates: &pb.VehicleStatusUpdates{
				SequenceNumber:       7,
				VehicleStatusUpdates: map[string]*pb.VehicleStatusUpdate{"vin": update},
			}},
		} {
			data, err := proto.Marshal(msg)
			assert.NoError(t, err)
			assert.NoError(t, conn.Write(r.Context(), websocket.MessageBinary, data))
		}

		_, data, err := conn.Read(r.Context())
		if !assert.NoError(t, err) {
			return
		}

		var ack pb.ClientMessage
		assert.NoError(t, proto.Unmarshal(data, &ack))
		acked <- ack.GetAcknowledgeVehicleStatusUpdates().GetSequenceNumber()
	}))
	defer srv.Close()

	uri := "ws" + strings.TrimPrefix(srv.URL, "http")
	updates, err := pushUpdates(t.Context(), util.NewLogger("test"), http.DefaultClient, uri, http.Header{"Authorization": {"token"}})
	require.NoError(t, err)
	assert.Equal(t, int64(2188), updates["vin"].GetOdo().GetValue())
	assert.Equal(t, int64(7), <-acked)
}

func TestPushHeaders(t *testing.T) {
	for _, region := range []string{"EMEA", "APAC", "NORAM"} {
		t.Run(region, func(t *testing.T) {
			headers := pushHeaders("token", region)

			assert.Equal(t, "token", headers.Get("Authorization"))
			assert.Equal(t, "4.20.1", headers.Get("Ris-Sdk-Version"))
			assert.NotEmpty(t, headers.Get("X-Applicationname"))
		})
	}
}

func TestPushAttributes(t *testing.T) {
	valid := &pb.Metadata{}
	invalid := &pb.Metadata{Status: pb.AttributeStatus_VALUE_INVALID}

	intAttr := func(value int64, metadata *pb.Metadata) *pb.Int64Attribute {
		return &pb.Int64Attribute{Value: value, Metadata: metadata}
	}
	statusAttr := func(value pb.ChargingStatus, metadata *pb.Metadata) *pb.ChargingStatusAttribute {
		return &pb.ChargingStatusAttribute{Value: value, Metadata: metadata}
	}
	nowAttr := func(value pb.PrecondNow, metadata *pb.Metadata) *pb.PrecondNowAttribute {
		return &pb.PrecondNowAttribute{Value: value, Metadata: metadata}
	}
	activeAttr := func(value bool, metadata *pb.Metadata) *pb.BoolAttribute {
		return &pb.BoolAttribute{Value: value, Metadata: metadata}
	}

	na := api.ErrNotAvailable

	tc := []struct {
		name        string
		update      *pb.VehicleStatusUpdate
		odometer    float64
		odoErr      error
		status      api.ChargeStatus
		statusErr   error
		limitSoc    int64
		limitErr    error
		climater    bool
		climaterErr error
	}{
		{"charging", &pb.VehicleStatusUpdate{Odo: intAttr(2188, valid), Chargingstatus: statusAttr(pb.ChargingStatus_CHARGING, valid), MaxSoc: intAttr(80, valid), PrecondNow: nowAttr(pb.PrecondNow_ACTIVE, valid), PrecondActive: activeAttr(false, valid)}, 2188, nil, api.StatusC, nil, 80, nil, true, nil},
		{"plugged", &pb.VehicleStatusUpdate{Chargingstatus: statusAttr(pb.ChargingStatus_NO_CHARGING, valid), MaxSoc: intAttr(100, valid), PrecondActive: activeAttr(true, valid)}, 0, na, api.StatusB, nil, 100, nil, true, nil},
		{"no energy flow", &pb.VehicleStatusUpdate{Chargingstatus: statusAttr(pb.ChargingStatus_COMMUNICATION_WITH_EVSE_ACTIVE_NO_ENERGY_FLOW, valid)}, 0, na, api.StatusB, nil, 0, na, false, na},
		{"unplugged", &pb.VehicleStatusUpdate{Chargingstatus: statusAttr(pb.ChargingStatus_CHARGE_CABLE_UNPLUGGED, valid), PrecondNow: nowAttr(pb.PrecondNow_INACTIVE, valid)}, 0, na, api.StatusA, nil, 0, na, false, nil},
		{"failure", &pb.VehicleStatusUpdate{Chargingstatus: statusAttr(pb.ChargingStatus_CHARGING_ERROR, valid)}, 0, na, api.StatusB, nil, 0, na, false, na},
		{"unknown", &pb.VehicleStatusUpdate{Chargingstatus: statusAttr(pb.ChargingStatus_UNKNOWN, valid)}, 0, na, api.StatusNone, na, 0, na, false, na},
		{"undefined", &pb.VehicleStatusUpdate{Chargingstatus: statusAttr(99, valid)}, 0, na, api.StatusNone, na, 0, na, false, na},
		{"invalid", &pb.VehicleStatusUpdate{Odo: intAttr(2188, invalid), Chargingstatus: statusAttr(pb.ChargingStatus_CHARGING, invalid), MaxSoc: intAttr(80, invalid), PrecondNow: nowAttr(pb.PrecondNow_ACTIVE, invalid), PrecondActive: activeAttr(true, invalid)}, 0, na, api.StatusNone, na, 0, na, false, na},
		{"empty", &pb.VehicleStatusUpdate{Odo: intAttr(0, nil), Chargingstatus: statusAttr(0, nil), MaxSoc: intAttr(0, nil)}, 0, na, api.StatusNone, na, 0, na, false, na},
		{"missing", &pb.VehicleStatusUpdate{}, 0, na, api.StatusNone, na, 0, na, false, na},
	}

	for _, tc := range tc {
		t.Run(tc.name, func(t *testing.T) {
			v := &Provider{dataG: func() (*pb.VehicleStatusUpdate, error) {
				return tc.update, nil
			}}

			odometer, err := v.Odometer()
			require.ErrorIs(t, err, tc.odoErr)
			assert.InDelta(t, tc.odometer, odometer, 1e-6)

			status, err := v.Status()
			require.ErrorIs(t, err, tc.statusErr)
			assert.Equal(t, tc.status, status)

			limitSoc, err := v.GetLimitSoc()
			require.ErrorIs(t, err, tc.limitErr)
			assert.Equal(t, tc.limitSoc, limitSoc)

			climater, err := v.Climater()
			require.ErrorIs(t, err, tc.climaterErr)
			assert.Equal(t, tc.climater, climater)
		})
	}
}

func TestPushAckFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}

		data, err := proto.Marshal(&pb.PushMessage{VehicleStatusUpdates: &pb.VehicleStatusUpdates{
			VehicleStatusUpdates: map[string]*pb.VehicleStatusUpdate{"vin": update},
		}})
		assert.NoError(t, err)
		assert.NoError(t, conn.Write(r.Context(), websocket.MessageBinary, data))

		// drop the connection before the ack arrives
		conn.CloseNow()
	}))
	defer srv.Close()

	uri := "ws" + strings.TrimPrefix(srv.URL, "http")
	updates, err := pushUpdates(t.Context(), util.NewLogger("test"), http.DefaultClient, uri, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(2188), updates["vin"].GetOdo().GetValue())
}

func TestPush(t *testing.T) {
	v := &API{log: util.NewLogger("test"), identity: &Identity{}}

	v.identity.updatesG = func() (map[string]*pb.VehicleStatusUpdate, error) {
		return map[string]*pb.VehicleStatusUpdate{"WDD123": update}, nil
	}

	res, err := v.Push(" wdd123 ")
	require.NoError(t, err)
	assert.Equal(t, int64(2188), res.GetOdo().GetValue())

	_, err = v.Push("other")
	assert.Error(t, err)

	v.identity.updatesG = func() (map[string]*pb.VehicleStatusUpdate, error) {
		return nil, errors.New("unreachable")
	}

	_, err = v.Push("WDD123")
	assert.Error(t, err)
}

func TestLimitSoc(t *testing.T) {
	valid := &pb.Metadata{}
	unavailable := &pb.Metadata{Status: pb.AttributeStatus_VALUE_NOT_AVAILABLE}

	programs := func(metadata *pb.Metadata) *pb.ChargeProgramsAttribute {
		return &pb.ChargeProgramsAttribute{Metadata: metadata, Value: []*pb.ChargeProgramParameters{
			{ChargeProgram: pb.ChargeProgram_CHARGE_PROGRAM_DEFAULT, MaxSoc: 100},
			{ChargeProgram: pb.ChargeProgram_CHARGE_PROGRAM_HOME, MaxSoc: 80},
			{ChargeProgram: pb.ChargeProgram_CHARGE_PROGRAM_WORK},
		}}
	}
	selected := func(value pb.ChargeProgram, metadata *pb.Metadata) *pb.ChargeProgramAttribute {
		return &pb.ChargeProgramAttribute{Value: value, Metadata: metadata}
	}

	for _, tc := range []struct {
		name   string
		update *pb.VehicleStatusUpdate
		limit  int64
		err    error
	}{
		{"max soc first", &pb.VehicleStatusUpdate{MaxSoc: &pb.Int64Attribute{Value: 70, Metadata: valid}, ChargePrograms: programs(valid), SelectedChargeProgram: selected(pb.ChargeProgram_CHARGE_PROGRAM_HOME, valid)}, 70, nil},
		{"max soc unavailable", &pb.VehicleStatusUpdate{MaxSoc: &pb.Int64Attribute{Metadata: unavailable}, ChargePrograms: programs(valid), SelectedChargeProgram: selected(pb.ChargeProgram_CHARGE_PROGRAM_HOME, valid)}, 80, nil},
		{"default program", &pb.VehicleStatusUpdate{ChargePrograms: programs(valid), SelectedChargeProgram: selected(pb.ChargeProgram_CHARGE_PROGRAM_DEFAULT, valid)}, 100, nil},
		{"program without limit", &pb.VehicleStatusUpdate{ChargePrograms: programs(valid), SelectedChargeProgram: selected(pb.ChargeProgram_CHARGE_PROGRAM_WORK, valid)}, 0, api.ErrNotAvailable},
		{"undefined program", &pb.VehicleStatusUpdate{ChargePrograms: programs(valid), SelectedChargeProgram: selected(6, valid)}, 0, api.ErrNotAvailable},
		{"no selection", &pb.VehicleStatusUpdate{ChargePrograms: programs(valid)}, 0, api.ErrNotAvailable},
		{"programs unavailable", &pb.VehicleStatusUpdate{ChargePrograms: programs(unavailable), SelectedChargeProgram: selected(pb.ChargeProgram_CHARGE_PROGRAM_HOME, valid)}, 0, api.ErrNotAvailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := &Provider{dataG: func() (*pb.VehicleStatusUpdate, error) {
				return tc.update, nil
			}}

			limit, err := v.GetLimitSoc()
			require.ErrorIs(t, err, tc.err)
			assert.Equal(t, tc.limit, limit)
		})
	}
}

// encoded with the original vehicle-events.proto and client.proto
const (
	pushMessage = "2a0178c2018f010807128a010a0356494e1282010a0356494e1001da010e0a0210640a06080210501801120092030c080212080a060880d6f3c906d208061202100418019a090d088c1112001801220432313838aa0a0b09cdcccccccc0c48401200b20a0b0966666666666622401200ba0a021200da0a0408011200ba0b0708a20312001801f20b0408021200a20c06084512001801"
	pushAck     = "e201020807"
)

func TestPushWireFormat(t *testing.T) {
	msg, err := hex.DecodeString(pushMessage)
	require.NoError(t, err)

	acked := make(chan string, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(acked)

		conn, err := websocket.Accept(w, r, nil)
		if !assert.NoError(t, err) {
			return
		}
		defer conn.CloseNow()

		assert.NoError(t, conn.Write(r.Context(), websocket.MessageBinary, msg))

		_, data, err := conn.Read(r.Context())
		if assert.NoError(t, err) {
			acked <- hex.EncodeToString(data)
		}
	}))
	defer srv.Close()

	uri := "ws" + strings.TrimPrefix(srv.URL, "http")
	updates, err := pushUpdates(t.Context(), util.NewLogger("test"), http.DefaultClient, uri, nil)
	require.NoError(t, err)
	assert.Equal(t, pushAck, <-acked)

	v := &Provider{dataG: func() (*pb.VehicleStatusUpdate, error) {
		return updates["VIN"], nil
	}}

	soc, err := v.Soc()
	require.NoError(t, err)
	assert.Equal(t, 69.0, soc)

	rng, err := v.Range()
	require.NoError(t, err)
	assert.Equal(t, int64(418), rng)

	odometer, err := v.Odometer()
	require.NoError(t, err)
	assert.Equal(t, 2188.0, odometer)

	status, err := v.Status()
	require.NoError(t, err)
	assert.Equal(t, api.StatusB, status)

	limit, err := v.GetLimitSoc()
	require.NoError(t, err)
	assert.Equal(t, int64(80), limit)

	climater, err := v.Climater()
	require.NoError(t, err)
	assert.True(t, climater)

	lat, long, err := v.Position()
	require.NoError(t, err)
	assert.Equal(t, 48.1, lat)
	assert.Equal(t, 9.2, long)
}
