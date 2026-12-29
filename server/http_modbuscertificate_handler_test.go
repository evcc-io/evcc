package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/server/eebus"
	"github.com/evcc-io/evcc/util/certificate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModbusCertificate(t *testing.T) {
	t.Cleanup(func() { _ = settings.Delete(keys.ModbusCertificate) })

	var published any
	pub := func(_ string, val any) { published = val }

	call := func(h http.HandlerFunc, cc certificate.Certificate) int {
		b, err := json.Marshal(cc)
		require.NoError(t, err)
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(b))))
		return w.Code
	}

	stored := func() certificate.Certificate {
		var res certificate.Certificate
		require.NoError(t, settings.Json(keys.ModbusCertificate, &res))
		return res
	}

	newCertificate := func() certificate.Certificate {
		c, err := eebus.CreateCertificate()
		require.NoError(t, err)
		public, private, err := eebus.GetX509KeyPair(c)
		require.NoError(t, err)
		return certificate.Certificate{Public: public, Private: private}
	}

	update, remove := updateModbusCertificateHandler(pub), settingsDeleteJsonHandler(keys.ModbusCertificate, pub, certificate.Certificate{})

	first, other := newCertificate(), newCertificate()

	assert.Equal(t, http.StatusBadRequest, call(update, certificate.Certificate{Public: first.Public, Private: masked}), "no stored key")
	assert.Equal(t, http.StatusOK, call(update, first))
	assert.Equal(t, first, stored())
	assert.Equal(t, first, published)
	assert.Equal(t, certificate.Certificate{Public: first.Public, Private: masked}, first.Redacted())

	assert.Equal(t, http.StatusOK, call(update, certificate.Certificate{Public: first.Public, Private: masked}), "mask keeps the key")
	assert.Equal(t, first, stored())

	assert.Equal(t, http.StatusBadRequest, call(update, certificate.Certificate{Public: other.Public, Private: masked}), "key does not match")
	assert.Equal(t, http.StatusBadRequest, call(update, certificate.Certificate{Public: "foo", Private: "bar"}), "invalid")
	assert.Equal(t, first, stored())

	assert.Equal(t, http.StatusOK, call(update, other))
	assert.Equal(t, other, stored())

	combined := certificate.Certificate{Public: other.Private + other.Public + first.Public, Private: other.Private}
	assert.Equal(t, http.StatusBadRequest, call(update, certificate.Certificate{Public: first.Private, Private: first.Private}), "no certificate")
	assert.Equal(t, http.StatusOK, call(update, combined))
	assert.Equal(t, certificate.Certificate{Public: other.Public + first.Public, Private: other.Private}, published, "private key is not published")
	assert.Equal(t, published, stored())

	assert.Equal(t, http.StatusOK, call(remove, certificate.Certificate{}))
	assert.False(t, settings.Exists(keys.ModbusCertificate))
	assert.Equal(t, certificate.Certificate{}, published)
}
