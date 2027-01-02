package shutdown

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCleanupCancelsContext(t *testing.T) {
	// reset for repeated runs
	ctx, cancel = context.WithCancel(context.Background())
	handlers = nil

	devCtx, devCancel := context.WithCancel(Context())
	defer devCancel()

	var hookErr error
	Register(func() { hookErr = devCtx.Err() })

	var released bool
	AfterFunc(devCtx, func() {
		time.Sleep(10 * time.Millisecond)
		released = true
	})

	// a context that ended earlier does not block
	removed, remove := context.WithCancel(Context())
	AfterFunc(removed, func() {})
	remove()

	require.False(t, released, "teardown waits for the context")

	doneC := make(chan struct{})
	go Cleanup(doneC)
	<-doneC

	require.NoError(t, hookErr, "devices are alive during shutdown functions")
	require.ErrorIs(t, devCtx.Err(), context.Canceled)
	require.True(t, released, "cleanup waits for context teardown")
}
