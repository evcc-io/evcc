package mercedes

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"net/http"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/request"
	"github.com/evcc-io/evcc/util/transport"
	"github.com/evcc-io/evcc/vehicle/mercedes/pb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// encoded with the original vehicle-events.proto, holds attributes the reduced variant does not know
const widgetResponse = "0a1157314b303030303030303030305445535410019203020803aa0a1309cdcccccccc0c484012080a060880d6f3c906b20a1309666666666666224012080a060880d6f3c906ba0b1408a20312080a060880d6f3c90618012203343138a20c12084512080a060880d6f3c906180122023639b20d0412021004da100b090000000000207a401801"

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestStatus(t *testing.T) {
	body, err := hex.DecodeString(widgetResponse)
	require.NoError(t, err)

	v := &API{Helper: request.NewHelper(util.NewLogger("test")), log: util.NewLogger("test"), region: "EMEA"}
	v.Client.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, "/v1/vehicle/VIN/vehicleattributes", req.URL.Path)
		assert.Equal(t, "widget_tank", req.URL.Query().Get("usecase"))
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
	})

	p := &Provider{dataG: func() (*pb.VehicleStatusUpdate, error) {
		return v.Status("VIN")
	}}

	soc, err := p.Soc()
	require.NoError(t, err)
	assert.Equal(t, 69.0, soc)

	rng, err := p.Range()
	require.NoError(t, err)
	assert.Equal(t, int64(418), rng)

	lat, long, err := p.Position()
	require.NoError(t, err)
	assert.Equal(t, 48.1, lat)
	assert.Equal(t, 9.2, long)
}

func TestUpdate(t *testing.T) {
	body, err := hex.DecodeString(widgetResponse)
	require.NoError(t, err)

	var requests int
	v := &API{Helper: request.NewHelper(util.NewLogger("test")), log: util.NewLogger("test"), identity: &Identity{}}
	v.Client.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
		requests++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
	})

	v.identity.updatesG = func() (map[string]*pb.VehicleStatusUpdate, error) {
		return map[string]*pb.VehicleStatusUpdate{
			"VIN":     {FullUpdate: true, Soc: &pb.Int64Attribute{Value: 42}},
			"PARTIAL": {Odo: &pb.Int64Attribute{Value: 2188}},
		}, nil
	}

	res, err := v.Update("VIN")
	require.NoError(t, err)
	assert.Equal(t, int64(42), res.GetSoc().GetValue())
	assert.Zero(t, requests, "push succeeded")

	// vehicle missing in push
	res, err = v.Update("OTHER")
	require.NoError(t, err)
	assert.Equal(t, int64(69), res.GetSoc().GetValue())
	assert.Equal(t, 1, requests)

	// partial update in push
	res, err = v.Update("PARTIAL")
	require.NoError(t, err)
	assert.Equal(t, int64(69), res.GetSoc().GetValue())
	assert.Equal(t, 2, requests)

	// push failed
	v.identity.updatesG = func() (map[string]*pb.VehicleStatusUpdate, error) {
		return nil, errors.New("unreachable")
	}

	res, err = v.Update("VIN")
	require.NoError(t, err)
	assert.Equal(t, int64(69), res.GetSoc().GetValue())
	assert.Equal(t, 3, requests)
}

func TestStatusOs(t *testing.T) {
	body, err := hex.DecodeString(widgetResponse)
	require.NoError(t, err)

	for _, tc := range []struct {
		name    string
		android int
		os      []string
		err     bool
	}{
		{"android", http.StatusOK, []string{"android 14"}, false},
		{"android rejected", http.StatusBadRequest, []string{"android 14", RisOsName + " " + RisOsVersion}, false},
		{"unauthorized", http.StatusUnauthorized, []string{"android 14"}, true},
		{"server error", http.StatusInternalServerError, []string{"android 14"}, true},
		{"rate limit", http.StatusTooManyRequests, []string{"android 14"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var os []string
			v := &API{Helper: request.NewHelper(util.NewLogger("test")), log: util.NewLogger("test"), region: "EMEA"}
			v.Client.Transport = &transport.Decorator{
				Decorator: defaultHeaders(mbheaders(false, "EMEA")),
				Base: roundTripper(func(req *http.Request) (*http.Response, error) {
					os = append(os, req.Header.Get("Ris-Os-Name")+" "+req.Header.Get("Ris-Os-Version"))
					assert.Equal(t, XApplicationNameEMEA, req.Header.Get("X-Applicationname"))

					code := http.StatusOK
					if req.Header.Get("Ris-Os-Name") == "android" {
						code = tc.android
					}
					return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
				}),
			}

			res, err := v.Status("VIN")
			assert.Equal(t, tc.os, os)
			if tc.err {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, int64(69), res.GetSoc().GetValue())
		})
	}
}

func TestStatusAttributes(t *testing.T) {
	valid := &pb.Metadata{}
	invalid := &pb.Metadata{Status: pb.AttributeStatus_VALUE_INVALID}

	for _, tc := range []struct {
		name string
		res  *pb.VehicleStatusUpdate
		err  error
	}{
		{"missing", &pb.VehicleStatusUpdate{}, api.ErrNotAvailable},
		{"invalid", &pb.VehicleStatusUpdate{
			Soc:           &pb.Int64Attribute{Value: 50, Metadata: invalid},
			Rangeelectric: &pb.Int64Attribute{Value: 50, Metadata: invalid},
			PositionLat:   &pb.DoubleAttribute{Value: 50, Metadata: invalid},
			PositionLong:  &pb.DoubleAttribute{Value: 50, Metadata: invalid},
		}, api.ErrNotAvailable},
		{"zero without metadata", &pb.VehicleStatusUpdate{
			Soc:           &pb.Int64Attribute{},
			Rangeelectric: &pb.Int64Attribute{},
			PositionLat:   &pb.DoubleAttribute{},
			PositionLong:  &pb.DoubleAttribute{},
		}, api.ErrNotAvailable},
		{"not finite", &pb.VehicleStatusUpdate{
			PositionLat:  &pb.DoubleAttribute{Value: math.NaN(), Metadata: valid},
			PositionLong: &pb.DoubleAttribute{Value: math.Inf(1), Metadata: valid},
		}, api.ErrNotAvailable},
		{"zero", &pb.VehicleStatusUpdate{
			Soc:           &pb.Int64Attribute{Metadata: valid},
			Rangeelectric: &pb.Int64Attribute{Metadata: valid},
			PositionLat:   &pb.DoubleAttribute{Metadata: valid},
			PositionLong:  &pb.DoubleAttribute{Metadata: valid},
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Provider{dataG: func() (*pb.VehicleStatusUpdate, error) {
				return tc.res, nil
			}}

			soc, err := p.Soc()
			assert.ErrorIs(t, err, tc.err)
			assert.Zero(t, soc)

			rng, err := p.Range()
			assert.ErrorIs(t, err, tc.err)
			assert.Zero(t, rng)

			_, _, err = p.Position()
			assert.ErrorIs(t, err, tc.err)
		})
	}
}
