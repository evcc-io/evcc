package vehicle

import (
	"errors"
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	mazda "github.com/tah78/mazda-go"
	"golang.org/x/oauth2"
)

func TestMazdaIdentityToken(t *testing.T) {
	key := "test." + t.Name()
	t.Cleanup(func() { settings.SetString(key, "") })

	log := util.NewLogger("test")
	o := &mazdaIdentity{log: log, redact: log.RotatingSlot(), subject: "mazda.test", tokenKey: key}

	_, err := o.Token()
	_, ok := errors.AsType[*api.ErrLoginRequired](err)
	assert.True(t, ok, "login required before login")

	require.Error(t, o.finishToken(&oauth2.Token{AccessToken: "access"}), "missing refresh token")
	assert.False(t, o.Authenticated())

	require.NoError(t, o.finishToken(&oauth2.Token{AccessToken: "access", RefreshToken: "refresh"}))

	token, err := o.Token()
	require.NoError(t, err)
	assert.Equal(t, "access", token.AccessToken)

	var persisted oauth2.Token
	require.NoError(t, settings.Json(key, &persisted))
	assert.Equal(t, "refresh", persisted.RefreshToken)

	require.NoError(t, o.Logout())
	assert.False(t, o.Authenticated())
	assert.False(t, settings.Exists(key))
}

func TestMazdaIdentityRefreshError(t *testing.T) {
	key := "test." + t.Name()
	refreshKey := key + ".refreshFailedAt"
	t.Cleanup(func() {
		settings.SetString(key, "")
		settings.SetString(refreshKey, "")
	})

	log := util.NewLogger("test")
	o := &mazdaIdentity{
		log:              log,
		subject:          "mazda.test",
		tokenKey:         key,
		refreshFailedKey: refreshKey,
		token:            &oauth2.Token{AccessToken: "access", RefreshToken: "refresh"},
	}

	operationFailed := &mazda.APIError{Code: mazda.CodeOperationFailed, Msg: "Operation Failed"}

	// other errors stay transient and do not start the grace period
	other := errors.New("timeout")
	require.ErrorIs(t, o.refreshErrorLocked(other), other)
	assert.True(t, o.refreshFailedAt.IsZero())
	assert.False(t, settings.Exists(refreshKey))

	// the first refusal starts and persists the grace period but keeps the token
	require.ErrorIs(t, o.refreshErrorLocked(operationFailed), operationFailed)
	assert.False(t, o.refreshFailedAt.IsZero())
	assert.NotNil(t, o.token)

	ts, err := settings.Int(refreshKey)
	require.NoError(t, err)
	assert.Equal(t, o.refreshFailedAt.Unix(), ts)

	// within the grace period the token is kept
	o.refreshFailedAt = time.Now().Add(-refreshGrace / 2)
	require.ErrorIs(t, o.refreshErrorLocked(operationFailed), operationFailed)
	assert.NotNil(t, o.token)

	// after the grace period a new login is requested
	o.refreshFailedAt = time.Now().Add(-refreshGrace - time.Minute)
	_, ok := errors.AsType[*api.ErrLoginRequired](o.refreshErrorLocked(operationFailed))
	assert.True(t, ok)
	assert.Nil(t, o.token)
	assert.False(t, settings.Exists(refreshKey))
}
