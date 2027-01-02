package config

import (
	"errors"
	"fmt"
	"slices"
	"sync"
)

type handler[T any] struct {
	mu      sync.RWMutex
	topic   string
	devices []Device[T]
}

type Operation string

const (
	OpAdd    Operation = "add"
	OpDelete Operation = "del"
	OpUpdate Operation = "update"
)

var ErrNotFound = errors.New("not found")

func (cp *handler[T]) Subscribe(fn func(Operation, Device[T])) {
	if err := bus.Subscribe(cp.topic, fn); err != nil {
		panic(err)
	}
}

// Devices returns the handlers devices
func (cp *handler[T]) Devices() []Device[T] {
	cp.mu.RLock()
	defer cp.mu.RUnlock()

	// Delete shifts the slice in place
	return slices.Clone(cp.devices)
}

// Add adds device and config
func (cp *handler[T]) Add(dev Device[T]) error {
	conf := dev.Config()

	if conf.Name == "" {
		return errors.New("missing name")
	}

	if _, err := cp.ByName(conf.Name); err == nil {
		return fmt.Errorf("duplicate name: %s already defined and must be unique", conf.Name)
	}

	cp.mu.Lock()
	cp.devices = append(cp.devices, dev)
	cp.mu.Unlock()

	// publish the device with the instance it had before its update
	if d, ok := dev.(interface{ onReplace(func(old T)) }); ok {
		d.onReplace(func(old T) {
			bus.Publish(cp.topic, OpUpdate, NewStaticDevice(dev.Config(), old))
		})
	}

	bus.Publish(cp.topic, OpAdd, dev)

	return nil
}

// Delete deletes device
func (cp *handler[T]) Delete(name string) error {
	cp.mu.Lock()

	for i, dev := range cp.devices {
		if name == dev.Config().Name {
			cp.devices = append(cp.devices[:i], cp.devices[i+1:]...)
			cp.mu.Unlock()

			bus.Publish(cp.topic, OpDelete, dev)
			return nil
		}
	}
	cp.mu.Unlock()

	return fmt.Errorf("%w: %s", ErrNotFound, name)
}

// ByName provides device by name
func (cp *handler[T]) ByName(name string) (Device[T], error) {
	cp.mu.RLock()
	defer cp.mu.RUnlock()

	for _, dev := range cp.devices {
		if name == dev.Config().Name {
			return dev, nil
		}
	}

	return nil, fmt.Errorf("%w: %s", ErrNotFound, name)
}
