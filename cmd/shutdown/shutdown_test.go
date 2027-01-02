package shutdown

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCleanupCancelsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(Context())
	defer cancel()

	var hookErr error
	Register(func() { hookErr = ctx.Err() })

	var released bool
	AfterFunc(ctx, func() {
		time.Sleep(10 * time.Millisecond)
		released = true
	})

	// a context that ended earlier does not block
	removed, remove := context.WithCancel(Context())
	AfterFunc(removed, func() {})
	remove()

	doneC := make(chan struct{})
	go Cleanup(doneC)
	<-doneC

	require.NoError(t, hookErr, "devices are alive during shutdown functions")
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	require.True(t, released, "cleanup waits for context teardown")
}
