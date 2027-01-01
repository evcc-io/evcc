package core

import "time"

// sessionCounter derives the session value from a charger counter that the charger resets at
// transaction start. From connect until the transaction starts the value is undefined.
type sessionCounter[T float64 | time.Duration] struct {
	native     bool // provided by the charger, the loadpoint's own counters need no offset
	offset     T
	known      bool // otherwise the next reading becomes the offset
	beforeTxn  bool
	last, prev *T // readings of the current and the previous update cycle
}

// cycle records the reading of an update cycle, nil if unreadable
func (c *sessionCounter[T]) cycle(v *T) {
	c.prev, c.last = c.last, v
}

// connect takes the reading from before the connect was detected as offset, as the reading
// of the detecting cycle may already contain energy of a transaction charging since connect
func (c *sessionCounter[T]) connect(read func() (T, error)) {
	c.beforeTxn = true
	c.setOffset(c.prev, read)
}

// rebase continues counting from the current reading in a new session of a running transaction
func (c *sessionCounter[T]) rebase(read func() (T, error)) {
	if v, err := read(); err == nil {
		c.setOffset(&v, nil)
		return
	}
	c.setOffset(c.last, nil)
}

func (c *sessionCounter[T]) setOffset(v *T, read func() (T, error)) {
	if v == nil && read != nil {
		if f, err := read(); err == nil {
			v = &f
		}
	}

	var zero T
	c.offset, c.known = zero, v != nil || !c.native
	if v != nil && c.native {
		c.offset = *v
	}
}

// start marks the transaction start
func (c *sessionCounter[T]) start() {
	c.beforeTxn = false
}

// value returns the session value of a reading. A reading below the offset shows the charger's reset at transaction start.
func (c *sessionCounter[T]) value(v T) T {
	if !c.native {
		return v
	}

	switch {
	case !c.known:
		c.offset, c.known = v, true
	case v < c.offset:
		c.offset, c.beforeTxn = 0, false
	}

	return v - c.offset
}

func ptrIf[T any](ok bool, v T) *T {
	if !ok {
		return nil
	}
	return &v
}
