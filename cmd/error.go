package cmd

import (
	"encoding/json"
	"errors"
)

type Class int

//go:generate go tool enumer -type Class -trimprefix Class -transform=lower -text
const (
	_ Class = iota
	ClassConfigFile
	ClassMeter
	ClassCharger
	ClassVehicle
	ClassTariff
	ClassCircuit
	ClassSite
	ClassMqtt
	ClassDatabase
	ClassModbusProxy
	ClassEEBus
	ClassJavascript
	ClassGo
	ClassHEMS
	ClassSHM
	ClassInflux
	ClassMessenger
	ClassSponsorship
	ClassLoadpoint
	ClassCurtailer
	ClassTempSensor
)

// FatalError is an error that can be marshaled
type FatalError struct {
	err error
}

func (e *FatalError) Error() string {
	return e.err.Error()
}

func (e FatalError) MarshalJSON() ([]byte, error) {
	if je, ok := e.err.(json.Marshaler); ok {
		return je.MarshalJSON()
	}

	return json.Marshal(struct {
		Error string `json:"error"`
	}{
		Error: e.err.Error(),
	})
}

// DeviceError indicates the specific device that failed
type DeviceError struct {
	Name string
	err  error
}

func (e *DeviceError) Error() string {
	return "[" + e.Name + "] " + e.err.Error()
}

// ClassError indicates the class of devices that failed
type ClassError struct {
	Class Class
	err   error
}

func (e *ClassError) Error() string {
	return e.Class.String() + " " + e.err.Error()
}

func (e ClassError) MarshalJSON() ([]byte, error) {
	res := struct {
		Class  string `json:"class"`
		Device string `json:"device,omitempty"`
		Error  string `json:"error"`
	}{
		Class: e.Class.String(),
		Error: e.err.Error(),
	}

	if de, ok := errors.AsType[*DeviceError](e.err); ok {
		res.Device = de.Name
	}

	return json.Marshal(res)
}

// fatalErrors flattens joined errors into one entry per failed device
func fatalErrors(err error) []error {
	var res []error

	if uw, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range uw.Unwrap() {
			res = append(res, fatalErrors(e)...)
		}
		return res
	}

	if ce, ok := err.(*ClassError); ok {
		if uw, ok := ce.err.(interface{ Unwrap() []error }); ok {
			for _, e := range uw.Unwrap() {
				res = append(res, fatalErrors(&ClassError{ce.Class, e})...)
			}
			return res
		}
	}

	return []error{wrapFatalError(err)}
}

func wrapErrorWithClass(class Class, err error) error {
	if err == nil {
		return nil
	}

	return &ClassError{
		Class: class,
		err:   err,
	}
}
