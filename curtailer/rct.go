package curtailer

import (
	"context"
	"encoding/binary"
	"math"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/meter"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/rct"
)

func init() {
	registry.AddCtx("rct", NewRCTFromConfig)
}

// NewRCTFromConfig creates an RCT curtailer from generic config
func NewRCTFromConfig(ctx context.Context, other map[string]any) (api.Curtailer, error) {
	cc := struct {
		Uri   string
		Cache time.Duration
	}{
		Cache: 30 * time.Second,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	conn, err := meter.RCTConnection(ctx, cc.Uri, cc.Cache)
	if err != nil {
		return nil, err
	}

	curtailed := func() (int, error) {
		r, err := conn.QueryFloat32(rct.BufVControlPowerReduction)
		// round, the float32 round-trip does not reproduce the written percent exactly
		return int(math.Round(float64(r) * 100)), err
	}

	curtail := func(percent int) error {
		data := make([]byte, 4)
		binary.BigEndian.PutUint32(data, math.Float32bits(float32(percent)/100))
		return conn.Write(rct.BufVControlPowerReduction, data)
	}

	return implement.Curtailer(curtailed, curtail), nil
}
