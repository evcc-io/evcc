package server

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"filippo.io/age"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/site"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util/sponsor"
	"github.com/gorilla/handlers"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorStatus(t *testing.T) {
	// settings the optimizer decides on are rejected as conflict, not bad request
	assert.Equal(t, http.StatusConflict, errorStatus(core.ErrOptimizerAutomatic))
	assert.Equal(t, http.StatusConflict, errorStatus(fmt.Errorf("smart cost limit: %w", core.ErrOptimizerAutomatic)))
	assert.Equal(t, http.StatusBadRequest, errorStatus(errors.New("boom")))
}

func TestOptimizerAutomaticWithoutSponsor(t *testing.T) {
	require.False(t, sponsor.IsAuthorized())

	settings.SetBool(keys.Experimental, true)
	settings.SetBool(keys.Optimizer, true)
	settings.SetString(keys.OptimizerAutomatic, core.OptimizerAutomaticFull)
	t.Cleanup(func() {
		settings.SetBool(keys.Experimental, false)
		settings.SetBool(keys.Optimizer, false)
		settings.SetString(keys.OptimizerAutomatic, core.OptimizerAutomaticOff)
	})

	site := &core.Site{}

	t.Setenv("OPTIMIZER_URI", "")
	assert.False(t, site.Automatic())

	t.Setenv("OPTIMIZER_URI", "http://localhost:7050")
	assert.True(t, site.Automatic())
}

func encryptedBackup(t *testing.T, plain []byte, password string) []byte {
	t.Helper()

	var buf bytes.Buffer
	require.NoError(t, encryptBackup(&buf, bytes.NewReader(plain), password))

	return buf.Bytes()
}

func TestBackupEncryption(t *testing.T) {
	// larger than one age chunk (64 KiB)
	plain := append([]byte("SQLite format 3\x00"), bytes.Repeat([]byte("evcc"), 50_000)...)
	encrypted := encryptedBackup(t, plain, "secret")

	t.Run("roundtrip", func(t *testing.T) {
		assert.True(t, bytes.HasPrefix(encrypted, []byte("age-encryption.org/v1\n")))
		assert.NotContains(t, string(encrypted), "evccevcc")

		r, err := decryptBackup(bytes.NewReader(encrypted), "secret")
		require.NoError(t, err)
		res, err := io.ReadAll(r)
		require.NoError(t, err)
		assert.Equal(t, plain, res)
	})

	t.Run("wrong password", func(t *testing.T) {
		_, err := decryptBackup(bytes.NewReader(encrypted), "wrong")
		assert.ErrorIs(t, err, errBackupPassword)
	})

	t.Run("missing password", func(t *testing.T) {
		_, err := decryptBackup(bytes.NewReader(encrypted), "")
		assert.ErrorIs(t, err, errBackupPassword)
	})

	t.Run("plain database passes through", func(t *testing.T) {
		r, err := decryptBackup(bytes.NewReader(plain), "secret")
		require.NoError(t, err)
		res, err := io.ReadAll(r)
		require.NoError(t, err)
		assert.Equal(t, plain, res)
	})

	t.Run("truncated file fails", func(t *testing.T) {
		r, err := decryptBackup(bytes.NewReader(encrypted[:len(encrypted)-100]), "secret")
		require.NoError(t, err)
		_, err = io.ReadAll(r)
		assert.Error(t, err)
	})

	t.Run("source error fails", func(t *testing.T) {
		err := encryptBackup(io.Discard, iotest.ErrReader(errors.New("read failed")), "secret")
		assert.ErrorContains(t, err, "read failed")
	})

	t.Run("readable by stock age", func(t *testing.T) {
		identity, err := age.NewScryptIdentity("secret")
		require.NoError(t, err)
		r, err := age.Decrypt(bytes.NewReader(encrypted), identity)
		require.NoError(t, err)
		res, err := io.ReadAll(r)
		require.NoError(t, err)
		assert.Equal(t, plain, res)
	})

	t.Run("accepts stock age file", func(t *testing.T) {
		recipient, err := age.NewScryptRecipient("secret")
		require.NoError(t, err)
		var buf bytes.Buffer
		w, err := age.Encrypt(&buf, recipient)
		require.NoError(t, err)
		_, err = w.Write(plain)
		require.NoError(t, err)
		require.NoError(t, w.Close())

		r, err := decryptBackup(&buf, "secret")
		require.NoError(t, err)
		res, err := io.ReadAll(r)
		require.NoError(t, err)
		assert.Equal(t, plain, res)
	})
}

func TestBackupRestoreHandlers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "evcc.db")
	require.NoError(t, db.NewInstance("sqlite", path))
	t.Cleanup(func() { require.NoError(t, db.NewInstance("sqlite", ":memory:")) })

	marker := func() string {
		var v string
		require.NoError(t, db.Instance.Raw("SELECT v FROM marker").Scan(&v).Error)
		return v
	}
	require.NoError(t, db.Instance.Exec("CREATE TABLE marker (v text)").Error)
	require.NoError(t, db.Instance.Exec("INSERT INTO marker VALUES ('backup')").Error)

	backup := func(header http.Header) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/db/backup", nil)
		req.Header = header
		w := httptest.NewRecorder()
		getBackup().ServeHTTP(w, req)
		return w
	}

	// an empty password must not silently return an unencrypted backup
	assert.Equal(t, http.StatusBadRequest, backup(http.Header{backupPasswordHeader: {""}}).Code)

	plain := backup(http.Header{})
	require.Equal(t, http.StatusOK, plain.Code)
	assert.Contains(t, plain.Header().Get("Content-Disposition"), `.db"`)
	assert.True(t, bytes.HasPrefix(plain.Body.Bytes(), []byte("SQLite format 3")))

	encrypted := backup(http.Header{backupPasswordHeader: {"secret"}})
	require.Equal(t, http.StatusOK, encrypted.Code)
	assert.Contains(t, encrypted.Header().Get("Content-Disposition"), `.db.age"`)
	data := encrypted.Body.Bytes()
	require.True(t, bytes.HasPrefix(data, []byte(backupMagic)))

	// non-ascii passwords arrive as encoded word
	encoded := backup(http.Header{backupPasswordHeader: {"=?UTF-8?B?cMOkc3N3w7ZydOKCrDE=?="}})
	require.Equal(t, http.StatusOK, encoded.Code)
	_, err := decryptBackup(bytes.NewReader(encoded.Body.Bytes()), "pässwört€1")
	require.NoError(t, err)

	require.NoError(t, db.Instance.Exec("UPDATE marker SET v = 'live'").Error)

	var shutdowns int
	restore := func(file []byte, password string) int {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		part, err := mw.CreateFormFile("file", "backup")
		require.NoError(t, err)
		_, err = part.Write(file)
		require.NoError(t, err)
		require.NoError(t, mw.Close())

		req := httptest.NewRequest(http.MethodPost, "/db/restore", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set(backupPasswordHeader, password)
		w := httptest.NewRecorder()
		restoreDatabase(func() { shutdowns++ }).ServeHTTP(w, req)
		return w.Code
	}

	// rejected uploads leave the live database untouched
	assert.Equal(t, http.StatusUnprocessableEntity, restore(data, ""))
	assert.Equal(t, http.StatusUnprocessableEntity, restore(data, "wrong"))
	assert.Equal(t, http.StatusBadRequest, restore(data[:len(data)-100], "secret"))
	assert.Zero(t, shutdowns)
	assert.Equal(t, "live", marker())

	// a slow restore outlasts the server's read and write timeout
	srv := httptest.NewUnstartedServer(restoreDatabase(func() { shutdowns++ }))
	srv.Config.ReadTimeout = 100 * time.Millisecond
	srv.Config.WriteTimeout = 100 * time.Millisecond
	srv.Start()
	defer srv.Close()

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		part, _ := mw.CreateFormFile("file", "backup")
		_, _ = part.Write(data[:len(data)/2])
		time.Sleep(500 * time.Millisecond)
		_, _ = part.Write(data[len(data)/2:])
		_ = mw.Close()
		_ = pw.Close()
	}()

	req, err := http.NewRequest(http.MethodPost, srv.URL, pr)
	require.NoError(t, err)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(backupPasswordHeader, "secret")
	resp, err := srv.Client().Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	// shutdown runs after the response is flushed, wait for the handler to return
	srv.Close()
	assert.Equal(t, 1, shutdowns)

	// restore closes the database
	require.NoError(t, db.NewInstance("sqlite", path))
	assert.Equal(t, "backup", marker())
}

func TestJsonWriteLimited(t *testing.T) {
	// shared references keep the value small while its encoding doubles per level
	var nested any = 1
	for range 100 {
		nested = map[string]any{"a": nested, "b": nested}
	}

	for _, tc := range []struct {
		name    string
		data    any
		status  int
		body    string
		aborted bool
	}{
		{"small", map[string]any{"b": "<1>", "a": []any(nil)}, http.StatusOK, `{"a":null,"b":"\u003c1\u003e"}`, false},
		{"unencodable", math.NaN(), http.StatusBadRequest, "", false},
		{"single large value", strings.Repeat("x", maxJqResultBytes), http.StatusBadRequest, "", false},
		{"streamed large value", nested, http.StatusOK, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(handlers.CompressHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				jsonWriteLimited(w, tc.data, maxJqResultBytes)
			})))
			defer srv.Close()

			resp, err := http.Get(srv.URL)
			require.NoError(t, err)
			defer resp.Body.Close()

			assert.Equal(t, tc.status, resp.StatusCode)

			body, err := io.ReadAll(resp.Body)
			assert.LessOrEqual(t, len(body), maxJqResultBytes)
			if tc.aborted {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tc.body != "" {
				assert.Equal(t, tc.body, string(body))
			}
		})
	}
}

type gridDischargeSite struct {
	site.API
	country string
	mode    api.BatteryGridDischarge
}

func (s *gridDischargeSite) GetCountry() string                                { return s.country }
func (s *gridDischargeSite) GetBatteryGridDischarge() api.BatteryGridDischarge { return s.mode }
func (s *gridDischargeSite) SetBatteryGridDischarge(m api.BatteryGridDischarge) error {
	s.mode = m
	return nil
}

// TestBatteryGridDischargeConfirmation verifies that each more permissive mode needs confirmation
func TestBatteryGridDischargeConfirmation(t *testing.T) {
	const off, solar, on = api.BatteryGridDischargeOff, api.BatteryGridDischargeSolar, api.BatteryGridDischargeOn

	for _, tc := range []struct {
		country  string
		from, to api.BatteryGridDischarge
		query    string
		status   int
	}{
		{"DE", off, solar, "", http.StatusPreconditionRequired},
		{"DE", off, on, "", http.StatusPreconditionRequired},
		{"DE", solar, on, "", http.StatusPreconditionRequired},
		{"", solar, on, "", http.StatusPreconditionRequired},
		{"DE", solar, on, "?force=true", http.StatusOK},
		{"DE", on, solar, "", http.StatusOK},
		{"DE", on, off, "", http.StatusOK},
		{"DE", solar, off, "", http.StatusOK},
		{"DE", on, on, "", http.StatusOK},
		{"NL", off, on, "", http.StatusOK},
	} {
		s := &gridDischargeSite{country: tc.country, mode: tc.from}
		req := mux.SetURLVars(httptest.NewRequest(http.MethodPost, "/"+tc.query, nil), map[string]string{"value": string(tc.to)})
		w := httptest.NewRecorder()
		batteryGridDischargeHandler(s)(w, req)

		assert.Equal(t, tc.status, w.Code, tc)
		if tc.status == http.StatusOK {
			assert.Equal(t, tc.to, s.mode, tc)
		} else {
			assert.Equal(t, tc.from, s.mode, tc)
		}
	}
}
