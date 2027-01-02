package server

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andig/mbserver"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type ratingHandler struct {
	mbserver.DummyHandler
	reads atomic.Int32
}

func (h *ratingHandler) HandleInputRegisters(req *mbserver.InputRegistersRequest) ([]uint16, error) {
	h.reads.Add(1)
	if req.Addr != 5000 {
		return nil, mbserver.ErrIllegalDataAddress
	}
	return []uint16{106}, nil
}

func TestParamDefaultHandler(t *testing.T) {
	l, err := net.Listen("tcp", "localhost:0")
	require.NoError(t, err)
	defer l.Close()

	file := filepath.Join(t.TempDir(), "foo.yaml")
	require.NoError(t, os.WriteFile(file, []byte(`
template: param-default
params:
  - name: usage
    choice: ["pv"]
  - name: modbus
    choice: ["tcpip"]
  - name: maxacpower
    default:
      source: modbus
      register: {address: 5000, type: input, decode: uint16}
      scale: 100
render: |
  maxacpower: {{ .maxacpower:default }}
`), 0o644))
	require.NoError(t, templates.Register(templates.Meter, file))

	h := new(ratingHandler)
	srv, err := mbserver.New(h)
	require.NoError(t, err)
	require.NoError(t, srv.Start(l))
	defer func() { _ = srv.Stop() }()

	router := mux.NewRouter()
	router.HandleFunc("/default/{class:[a-z]+}/{param:[a-z0-9]+}", paramDefaultHandler)

	post := func(param, extra string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"type": "template", "template": "param-default", "usage": "pv", "modbus": "tcpip",
			"host": "127.0.0.1", "port": %d, "id": 1, "deviceTitle": "foo"%s}`, l.Addr().(*net.TCPAddr).Port, extra)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/default/meter/"+param, strings.NewReader(body)))
		return w
	}

	// the configured value does not hide the device value, further reads are cached
	for _, extra := range []string{"", `, "maxacpower": 5000`} {
		w := post("maxacpower", extra)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.JSONEq(t, `["10600"]`, w.Body.String())
	}
	assert.Equal(t, int32(1), h.reads.Load())

	// no plugin default
	assert.Equal(t, http.StatusBadRequest, post("usage", "").Code)
}
