package meter

import (
	"errors"
	"fmt"
	"time"

	"github.com/spali/go-rscp/rscp"
	"github.com/spf13/cast"
)

const e3dcBusyRetryFallback = 15 * time.Second

var errE3dcRemoteBusy = errors.New(rscp.ERR_ALREADY_IN_USE.String())

type e3dcBusyError struct {
	retryAfter time.Duration
}

// Error includes the retry delay so logs show when the controller can try again.
func (e *e3dcBusyError) Error() string {
	return fmt.Sprintf("%s (retry in %s)", errE3dcRemoteBusy, e.retryAfter)
}

// Unwrap lets errors.Is recognize a busy device regardless of the retry delay.
func (e *e3dcBusyError) Unwrap() error { return errE3dcRemoteBusy }

// Access is serialized with connection changes by E3dc.mu.
type e3dcRemoteControl struct {
	active bool
}

type e3dcSend func(rscp.Message) ([]rscp.Message, error)

// e3dcRetryInfo scans replies and nested fields for a busy error and the longest retry hint.
// It interprets positive integer TIME_TO_RETRY values as seconds.
func e3dcRetryInfo(messages []rscp.Message) (bool, time.Duration) {
	var busy bool
	var delay time.Duration
	for _, msg := range messages {
		if msg.DataType == rscp.Error {
			busy = busy || cast.ToUint32(msg.Value) == uint32(rscp.ERR_ALREADY_IN_USE)
		} else if fields, ok := msg.Value.([]rscp.Message); ok {
			nested, wait := e3dcRetryInfo(fields)
			busy = busy || nested
			delay = max(delay, wait)
		} else if msg.Tag == rscp.EMS_PARAM_TIME_TO_RETRY {
			switch msg.Value.(type) {
			case uint8, int8, uint16, int16, uint32, int32, uint64, int64:
				seconds, err := cast.ToInt64E(msg.Value)
				if err == nil && seconds > 0 && seconds <= int64((1<<63-1)/time.Second) {
					delay = max(delay, time.Duration(seconds)*time.Second)
				}
			}
		}
	}
	return busy, delay
}

// request validates the response and clears ownership if the device reports a conflict.
// For a busy SET_POWER reply without a retry hint, it queries the remote control status once.
func (r *e3dcRemoteControl) request(send e3dcSend, req rscp.Message, expected rscp.Tag) error {
	replies, err := send(req)
	if err != nil {
		return fmt.Errorf("%s: %w", req.Tag, err)
	}
	if busy, delay := e3dcRetryInfo(replies); busy {
		r.active = false
		if delay == 0 && expected == rscp.EMS_SET_POWER {
			status, statusErr := send(rscp.Message{Tag: rscp.EMS_REQ_REMOTE_CONTROL_STATUS})
			if statusErr == nil && len(status) == 1 && status[0].Tag == rscp.EMS_REMOTE_CONTROL_STATUS {
				_, delay = e3dcRetryInfo(status)
			}
		}
		if delay == 0 {
			delay = e3dcBusyRetryFallback
		}
		return fmt.Errorf("%s: %w", req.Tag, &e3dcBusyError{retryAfter: delay})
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
