package shutdown

import (
	"context"
	"sync"
)

var (
	mu       sync.Mutex
	handlers = make([]func(), 0)

	ctx, cancel = context.WithCancel(context.Background())
	pending     sync.WaitGroup
)

// Register registers a function for executing on application shutdown
func Register(cb func()) {
	mu.Lock()
	handlers = append(handlers, cb)
	mu.Unlock()
}

// Context returns the parent of all device contexts, it is cancelled on application shutdown
func Context() context.Context {
	return ctx
}

// AfterFunc runs cb when ctx ends. Cleanup waits for cb, hence ctx must derive from Context.
func AfterFunc(ctx context.Context, cb func()) {
	mu.Lock()
	defer mu.Unlock()

	// Cleanup has cancelled and no longer accepts waits
	if Context().Err() != nil {
		context.AfterFunc(ctx, cb)
		return
	}

	pending.Add(1)
	context.AfterFunc(ctx, func() {
		defer pending.Done()
		cb()
	})
}

// Cleanup executes the registered shutdown functions when the stop channel closes
func Cleanup(doneC chan struct{}) {
	var wg sync.WaitGroup

	mu.Lock()
	for _, cb := range handlers {
		wg.Go(cb)
	}
	mu.Unlock()

	wg.Wait()

	// cancel after the shutdown functions, these may still use the devices
	mu.Lock()
	cancel()
	mu.Unlock()

	pending.Wait()

	close(doneC)
}
