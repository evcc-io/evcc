package config

import (
	"context"
	"sync"
)

type Device[T any] interface {
	Config() Named
	Instance() T
}

type ConfigurableDevice[T any] interface {
	Device[T]
	ID() int
	Properties() Properties
	Update(map[string]any, T, ...func(*Config)) error
	Replace(map[string]any, T, context.CancelFunc, ...func(*Config)) error
	Delete() error
}

var _ Device[any] = (*staticDevice[any])(nil)

type staticDevice[T any] struct {
	config   Named
	instance T
}

func NewStaticDevice[T any](config Named, instance T) Device[T] {
	return &staticDevice[T]{
		config:   config,
		instance: instance,
	}
}

func (d *staticDevice[T]) Config() Named {
	return d.config
}

func (d *staticDevice[T]) Instance() T {
	return d.instance
}

var _ ConfigurableDevice[any] = (*configurableDevice[any])(nil)

type configurableDevice[T any] struct {
	mu       sync.Mutex
	config   *Config
	instance T
	cancel   context.CancelFunc
}

// NewConfigurableDevice creates a device. The optional cancel func ends the instance's context.
func NewConfigurableDevice[T any](config *Config, instance T, cancel ...context.CancelFunc) ConfigurableDevice[T] {
	d := &configurableDevice[T]{
		config:   config,
		instance: instance,
	}
	if len(cancel) > 0 {
		d.cancel = cancel[0]
	}
	return d
}

func (d *configurableDevice[T]) Config() Named {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.config.Named()
}

func (d *configurableDevice[T]) Instance() T {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.instance
}

func (d *configurableDevice[T]) ID() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.config.ID
}

func (d *configurableDevice[T]) Properties() Properties {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.config.Properties
}

func (d *configurableDevice[T]) Update(config map[string]any, instance T, opt ...func(*Config)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.config.Update(config, opt...); err != nil {
		return err
	}
	d.instance = instance
	return nil
}

// Replace updates the config and swaps the instance, stopping the previous one
func (d *configurableDevice[T]) Replace(config map[string]any, instance T, cancel context.CancelFunc, opt ...func(*Config)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.config.Update(config, opt...); err != nil {
		return err
	}
	d.stop()
	d.instance = instance
	d.cancel = cancel
	return nil
}

// Delete deletes the config and stops the instance
func (d *configurableDevice[T]) Delete() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.config.Delete(); err != nil {
		return err
	}
	d.stop()
	return nil
}

func (d *configurableDevice[T]) stop() {
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
}
