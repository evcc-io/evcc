package eebus

type status int

const (
	StatusNormal     status = iota
	StatusFailsafe          // limited to the failsafe limits after the heartbeat was lost
	StatusInit              // limited to the failsafe limits after start, until the Energy Guard states a limit
	StatusAutonomous        // unlimited without Energy Guard, missing heartbeats are not a failsafe cause
)
