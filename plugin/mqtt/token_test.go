package mqtt

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"golang.org/x/oauth2"
)

func TestRunWithTokenBacksOff(t *testing.T) {
	for name, res := range map[string]error{
		"failed":      errors.New("connect"),
		"short-lived": nil,
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()

			var sessions atomic.Int32
			ts := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "token"})

			runWithToken(ctx, util.NewLogger("test"), ts, func(context.Context, *oauth2.Token) error {
				sessions.Add(1)
				return res
			}, backoff.NewConstantBackOff(100*time.Millisecond))

			// 3 or 4 sessions fit, a tight loop runs thousands
			assert.LessOrEqual(t, sessions.Load(), int32(4))
			assert.GreaterOrEqual(t, sessions.Load(), int32(2))
		})
	}
}
