package eebus

import "time"

type status int

const (
	StatusNormal     status = iota
	StatusFailsafe          // limited to the failsafe limits after the heartbeat was lost
	StatusInit              // limited to the failsafe limits after start, until the Energy Guard states a limit
	StatusAutonomous        // unlimited without Energy Guard, missing heartbeats are not a failsafe cause
)

// useCase is the LPC or LPP state machine. Both share the heartbeat, but each is left only on a
// following write of its own limit, an LPC write does not release LPP ([LPC-919/920] [LPP-919/920]).
type useCase struct {
	name          string
	status        status
	statusUpdated time.Time
	limitReceived time.Time // last limit of this use case written by the Energy Guard
}

func (u *useCase) setStatus(status status) {
	u.status = status
	u.statusUpdated = time.Now()
}

// failsafe reports whether the failsafe limit applies
func (u *useCase) failsafe() bool {
	return u.status == StatusInit || u.status == StatusFailsafe
}
