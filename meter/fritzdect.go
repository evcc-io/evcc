package meter

import (
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/meter/fritz"
	"github.com/evcc-io/evcc/meter/fritz/aha"
	"github.com/evcc-io/evcc/meter/fritz/smarthome"
	"github.com/evcc-io/evcc/util"
)

// AVM FritzBox AHA interface specifications:
// https://avm.de/fileadmin/user_upload/Global/Service/Schnittstellen/AHA-HTTP-Interface.pdf
// https://fritz.support/resources/SmarthomeRestApiFRITZOS82.html (REST API for FritzOS 8.2+)

func init() {
	registry.Add("fritzdect", NewFritzDECTFromConfig)
}

// NewFritzDECTFromConfig creates a fritzdect meter from generic config
func NewFritzDECTFromConfig(other map[string]any) (api.Meter, error) {
	cc := fritz.Settings{
		Unit: 1,
	}

	if err := util.DecodeOther(other, &cc); err != nil {
		return nil, err
	}

	if cc.User == "" || cc.Password == "" {
		return nil, api.ErrMissingCredentials
	}

	// Use new REST API if firmware82 is set, otherwise use legacy LUA API
	if cc.Firmware82 {
		conn, err := smarthome.NewConnection(cc.URI, cc.AIN, cc.User, cc.Password, cc.Unit)
		if err != nil {
			return nil, err
		}

		reduced, err := conn.ReducedResolution()
		if err != nil {
			return nil, err
		}

		m := &struct {
			implement.Caps
			api.Meter
		}{implement.New(), conn}

		// smart meters with reduced resolution have no meter reading, metrics integrate power instead
		if !reduced {
			implement.Has(m, implement.MeterEnergy(conn.TotalEnergy))
		}

		singlePhase, err := conn.HasSinglePhase()
		if err != nil {
			return nil, err
		}

		if singlePhase {
			implement.Has(m, implement.MeterCurrent(conn.Current))
			implement.Has(m, implement.MeterVoltage(conn.Voltage))
		}

		return m, nil
	}

	return aha.NewConnection(cc.URI, cc.AIN, cc.User, cc.Password)
}
