package eebus

import "time"

// setStatus sets the status of both use cases
func (c *EEBus) setStatus(status status) {
	c.lpc.setStatus(status)
	c.lpp.setStatus(status)
}

// status returns the common status of both use cases, -1 if they differ
func (c *EEBus) status() status {
	if c.lpc.status != c.lpp.status {
		return -1
	}
	return c.lpc.status
}

// setStatusUpdated sets when both use cases entered their status
func (c *EEBus) setStatusUpdated(ts time.Time) {
	c.lpc.statusUpdated, c.lpp.statusUpdated = ts, ts
}

// setLimitReceived marks a limit of both use cases as written at ts
func (c *EEBus) setLimitReceived(ts time.Time) {
	c.lpc.limitReceived, c.lpp.limitReceived = ts, ts
}
