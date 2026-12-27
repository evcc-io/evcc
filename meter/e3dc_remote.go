package meter

import (
	"errors"
	"fmt"

	"github.com/spali/go-rscp/rscp"
	"github.com/spf13/cast"
)

var errE3dcRemoteBusy = errors.New(rscp.ERR_ALREADY_IN_USE.String())

// Access is serialized with connection changes by E3dc.mu.
type e3dcRemoteControl struct {
	active bool
}

type e3dcSend func(rscp.Message) ([]rscp.Message, error)

// e3dcRemoteBusy recognizes conflicts in both top-level and nested responses.
func e3dcRemoteBusy(messages []rscp.Message) bool {
	for _, msg := range messages {
		if msg.DataType == rscp.Error && cast.ToUint32(msg.Value) == uint32(rscp.ERR_ALREADY_IN_USE) {
			return true
		}
		if fields, ok := msg.Value.([]rscp.Message); ok && e3dcRemoteBusy(fields) {
			return true
		}
	}
	return false
}

// checkRemoteControl requires an explicit inactive status after a rejected takeover.
func (m *E3dc) checkRemoteControl() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	status, err := m.retryMessage(rscp.Message{Tag: rscp.EMS_REQ_REMOTE_CONTROL_STATUS}, rscp.EMS_REMOTE_CONTROL_STATUS)
	if err != nil {
		return err
	}
	if err := rscpError(*status); err != nil {
		return err
	}
	fields, _ := status.Value.([]rscp.Message)
	for _, field := range fields {
		if field.Tag == rscp.EMS_PARAM_REMOTE_CONTROL_ACTIVE {
			if active, ok := field.Value.(bool); ok && field.DataType == rscp.Bool {
				if active {
					return errE3dcRemoteBusy
				}
				return nil
			}
			break
		}
	}
	return errors.New("missing or invalid e3dc remote control status")
}

// request validates the response and clears ownership if the device reports a conflict.
func (r *e3dcRemoteControl) request(send e3dcSend, req rscp.Message, expected rscp.Tag) error {
	replies, err := send(req)
	if err != nil {
		return fmt.Errorf("%s: %w", req.Tag, err)
	}
	if e3dcRemoteBusy(replies) {
		r.active = false
		return fmt.Errorf("%s: %w", req.Tag, errE3dcRemoteBusy)
	}
	if len(replies) != 1 {
		return fmt.Errorf("%s: unexpected response count: %d", req.Tag, len(replies))
	}
	res := replies[0]
	if err := rscpError(res); err != nil {
		return fmt.Errorf("%s: %w", req.Tag, err)
	}
	if res.Tag != expected {
		return fmt.Errorf("%s: unexpected response %s", req.Tag, res.Tag)
	}
	if expected == rscp.EMS_SET_POWER {
		switch res.DataType {
		case rscp.Int32:
			if _, ok := res.Value.(int32); ok {
				return nil
			}
		case rscp.Uint32:
			if _, ok := res.Value.(uint32); ok {
				return nil
			}
		case rscp.Container:
			fields, ok := res.Value.([]rscp.Message)
			if ok && len(fields) > 0 {
				return rscpError(fields...)
			}
		}
	} else if res.DataType == rscp.None || (res.DataType == rscp.Bool && res.Value == true) {
		return nil
	}
	return fmt.Errorf("%s: unconfirmed response (%s)", req.Tag, res.DataType)
}

// setPower takes control with the first confirmed SET_POWER command.
// Returning to automatic mode sends NORMAL followed by an explicit release.
func (r *e3dcRemoteControl) setPower(send e3dcSend, mode e3dcPowerMode, power int32) error {
	var err error
	if mode != e3dcPowerModeAuto || r.active {
		req := *rscp.NewMessage(rscp.EMS_REQ_SET_POWER, []rscp.Message{
			*rscp.NewMessage(rscp.EMS_REQ_SET_POWER_MODE, uint8(mode)),
			*rscp.NewMessage(rscp.EMS_REQ_SET_POWER_VALUE, power),
		})
		err = r.request(send, req, rscp.EMS_SET_POWER)
		if err == nil {
			r.active = true
		}
	}
	// NORMAL still holds control until explicitly released. A busy reply or reconnect clears ownership.
	if mode == e3dcPowerModeAuto && r.active {
		err = errors.Join(err, r.release(send))
	}
	return err
}

// release clears ownership only after confirmation or a reported conflict.
func (r *e3dcRemoteControl) release(send e3dcSend) error {
	err := r.request(send, rscp.Message{Tag: rscp.EMS_REQ_DEACTIVATE_REMOTE_CONTROL}, rscp.EMS_DEACTIVATE_REMOTE_CONTROL)
	if err == nil {
		r.active = false
	}
	return err
}
