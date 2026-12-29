package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util/certificate"
	"github.com/evcc-io/evcc/util/modbus"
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

	create, update, remove := createModbusCertificateHandler(pub), updateModbusCertificateHandler(pub), deleteModbusCertificateHandler(pub)

	require.Equal(t, http.StatusOK, call(create, certificate.Certificate{}))
	created := stored()
	assert.Equal(t, created, published)
	assert.Equal(t, certificate.Certificate{Public: created.Public, Private: masked}, created.Redacted())

	assert.Equal(t, http.StatusBadRequest, call(create, certificate.Certificate{}), "never replaced by creating")
	assert.Equal(t, http.StatusOK, call(update, certificate.Certificate{Public: created.Public, Private: masked}), "mask keeps the key")
	assert.Equal(t, created, stored())

	other, err := modbus.CreateCertificate()
	require.NoError(t, err)

	assert.Equal(t, http.StatusBadRequest, call(update, certificate.Certificate{Public: other.Public, Private: masked}), "key does not match")
	assert.Equal(t, http.StatusBadRequest, call(update, certificate.Certificate{Public: "foo", Private: "bar"}), "invalid")
	assert.Equal(t, created, stored())

	assert.Equal(t, http.StatusOK, call(update, other))
	assert.Equal(t, other, stored())

	assert.Equal(t, http.StatusOK, call(remove, certificate.Certificate{}))
	assert.False(t, settings.Exists(keys.ModbusCertificate))
	assert.Nil(t, published)
}
