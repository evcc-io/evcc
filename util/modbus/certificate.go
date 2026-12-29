package modbus

import (
	"crypto/tls"
	"errors"
	"fmt"
	"sync"

	"github.com/enbility/ship-go/cert"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util/certificate"
)

const certificateSetting = "modbus.certificate"

var certificateMu sync.Mutex

// clientCertificate returns the persistent client certificate, creating it on first use
func clientCertificate() (*tls.Certificate, error) {
	certificateMu.Lock()
	defer certificateMu.Unlock()

	var cc certificate.Certificate

	// devices pin the key on first contact, never replace an existing one that fails to load
	err := settings.Json(certificateSetting, &cc)
	if errors.Is(err, settings.ErrNotFound) {
		cc, err = createCertificate()
	}
	if err != nil {
		return nil, fmt.Errorf("modbus client certificate: %w", err)
	}

	res, err := tls.X509KeyPair([]byte(cc.Public), []byte(cc.Private))
	if err != nil {
		return nil, fmt.Errorf("modbus client certificate: %w", err)
	}

	return &res, nil
}

func createCertificate() (certificate.Certificate, error) {
	var res certificate.Certificate

	c, err := cert.CreateCertificate("", "evcc", "DE", "evcc")
	if err != nil {
		return res, err
	}

	if res.Public, res.Private, err = certificate.GetX509KeyPair(c); err != nil {
		return res, err
	}

	if err := settings.SetJson(certificateSetting, res); err != nil {
		return res, err
	}

	return res, settings.Persist()
}
