package server

import (
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"net/http"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util/certificate"
)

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

		// public is published, a combined file may contain the private key
		cc.Public = onlyCertificates(cc.Public)

		if err := settings.SetJson(keys.ModbusCertificate, cc); err != nil {
			jsonError(w, http.StatusInternalServerError, err)
			return
		}
		setConfigDirty()

		pub(keys.ModbusCertificate, cc)

		jsonWrite(w, true)
	}
}

func deleteModbusCertificateHandler(pub publisher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := settings.Delete(keys.ModbusCertificate); err != nil {
			jsonError(w, http.StatusInternalServerError, err)
			return
		}
		setConfigDirty()

		pub(keys.ModbusCertificate, certificate.Certificate{})

		jsonWrite(w, true)
	}
}

// onlyCertificates drops everything but the certificates from PEM data
func onlyCertificates(s string) string {
	var res []byte
	for block, rest := pem.Decode([]byte(s)); block != nil; block, rest = pem.Decode(rest) {
		if block.Type == "CERTIFICATE" {
			res = append(res, pem.EncodeToMemory(block)...)
		}
	}
	return string(res)
}
