// Package failsafe keeps a HEMS limiting consumption while its input is not readable
package failsafe

import (
	"time"

	"github.com/evcc-io/evcc/util"
)

// Timeout is how long an unreadable input keeps its last state,
// matching the missing heartbeat of the EEBus HEMS ([LPC-911])
const Timeout = 2 * time.Minute

// Input is a limit signal that turns active when it can't be read
type Input struct {
	log    *util.Logger
	get    func() (bool, error)
	known  bool      // read at least once
	failed time.Time // first of the current read errors
	active bool      // failsafe applies
}

// NewInput creates a limit signal with failsafe
func NewInput(log *util.Logger, get func() (bool, error)) *Input {
	return &Input{log: log, get: get}
}

// Get reads the signal. On error it returns true once the failsafe applies and
// false as long as the last state is to be kept. The first error always keeps it.
func (i *Input) Get() (bool, error) {
	val, err := i.get()

	if err == nil {
		if i.active {
			i.log.WARN.Println("input readable- leaving failsafe mode")
		}
		i.known, i.active, i.failed = true, false, time.Time{}
		return val, nil
	}

	switch {
	case i.failed.IsZero():
		i.failed = time.Now()
	// an input that was never read has no state worth keeping until the timeout
	case !i.active && (!i.known || time.Since(i.failed) >= Timeout):
		i.active = true
		i.log.WARN.Println("input not readable- entering failsafe mode")
	}

	return i.active, err
}
