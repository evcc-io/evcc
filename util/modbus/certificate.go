package modbus

import (
	"crypto/tls"
	"errors"
	"fmt"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util/certificate"
)

// clientCertificate returns the configured client certificate, or an empty one if there is none
func clientCertificate(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	var cc certificate.Certificate

	err := settings.Json(keys.ModbusCertificate, &cc)
	if errors.Is(err, settings.ErrNotFound) {
		return new(tls.Certificate), nil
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
