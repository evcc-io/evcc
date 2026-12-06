package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/evcc-io/evcc/backup"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRestoreRejectsInvalidFile(t *testing.T) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	fw, err := mw.CreateFormFile("file", "backup")
	require.NoError(t, err)
	_, err = fw.Write([]byte("not a database"))
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	req := httptest.NewRequest(http.MethodPost, "/api/db/restore", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	rec := httptest.NewRecorder()
	restoreDatabase(func() { t.Fatal("restore must not proceed") })(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	var res struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	assert.Equal(t, backup.ErrInvalidBackup.Error(), res.Error)
	assert.Equal(t, backup.CodeInvalidBackup, res.Code, "classified for the ui")
}
