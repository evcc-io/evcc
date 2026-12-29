package server

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util/certificate"
	"github.com/evcc-io/evcc/util/modbus"
)

// createModbusCertificateHandler creates a self-signed client certificate
func createModbusCertificateHandler(pub publisher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// devices pin the key on first contact, never replace an existing one
		if settings.Exists(keys.ModbusCertificate) {
			jsonError(w, http.StatusBadRequest, errors.New("certificate already exists"))
			return
		}

		cc, err := modbus.CreateCertificate()
		if err != nil {
			jsonError(w, http.StatusInternalServerError, err)
			return
		}

		saveModbusCertificate(w, pub, cc)
	}
}

// updateModbusCertificateHandler stores an uploaded client certificate
func updateModbusCertificateHandler(pub publisher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var cc certificate.Certificate
		if err := json.NewDecoder(r.Body).Decode(&cc); err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		if cc.Private == masked {
			var old certificate.Certificate
			if err := settings.Json(keys.ModbusCertificate, &old); err != nil {
				jsonError(w, http.StatusBadRequest, err)
				return
			}
			cc.Private = old.Private
		}

		if _, err := tls.X509KeyPair([]byte(cc.Public), []byte(cc.Private)); err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		saveModbusCertificate(w, pub, cc)
	}
}

func deleteModbusCertificateHandler(pub publisher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := settings.Delete(keys.ModbusCertificate); err != nil {
			jsonError(w, http.StatusInternalServerError, err)
			return
		}
		setConfigDirty()

		pub(keys.ModbusCertificate, nil)

		jsonWrite(w, true)
	}
}

func saveModbusCertificate(w http.ResponseWriter, pub publisher, cc certificate.Certificate) {
	err := settings.SetJson(keys.ModbusCertificate, cc)
	if err == nil {
		// don't risk losing a key that devices are about to pin
		err = settings.Persist()
	}
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err)
		return
	}
	setConfigDirty()

	pub(keys.ModbusCertificate, cc)

	jsonWrite(w, true)
}
