package shutdown

import (
	"sync"
)

var (
	mu       sync.Mutex
	nextID   uint64
	handlers = make(map[uint64]func())
)

// Register registers a function for executing on application shutdown.
// The returned function unregisters the callback.
func Register(cb func()) func() {
	mu.Lock()
	id := nextID
	nextID++
	handlers[id] = cb
	mu.Unlock()

	return func() {
		mu.Lock()
		delete(handlers, id)
		mu.Unlock()
	}
}

// Cleanup executes the registered shutdown functions when the stop channel closes
func Cleanup(doneC chan struct{}) {
	var wg sync.WaitGroup

	mu.Lock()
	callbacks := make([]func(), 0, len(handlers))
	for _, cb := range handlers {
		callbacks = append(callbacks, cb)
	}
	handlers = make(map[uint64]func())
	mu.Unlock()

	for _, cb := range callbacks {
		wg.Go(cb)
	}
	wg.Wait()
	close(doneC)
}
