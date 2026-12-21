package mqtt

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/eclipse/paho.golang/autopaho"
	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/util"
	"golang.org/x/oauth2"
)

// minSession is the shortest session that counts as successful, a token expiring at once must not renew in a tight loop
const minSession = 10 * time.Second

// RunWithToken runs session with a fresh token until ctx is done. A session returns to renew its token,
// failed and short-lived sessions are retried with backoff.
func RunWithToken(ctx context.Context, log *util.Logger, ts oauth2.TokenSource, session func(context.Context, *oauth2.Token) error) {
	bo := backoff.NewExponentialBackOff(backoff.WithInitialInterval(time.Second), backoff.WithMaxInterval(time.Minute), backoff.WithMaxElapsedTime(0))
	runWithToken(ctx, log, ts, session, bo)
}

func runWithToken(ctx context.Context, log *util.Logger, ts oauth2.TokenSource, session func(context.Context, *oauth2.Token) error, bo backoff.BackOff) {
	for ctx.Err() == nil {
		start := time.Now()

		token, err := ts.Token()
		if err != nil {
			if _, ok := errors.AsType[*api.ErrLoginRequired](err); !ok {
				log.ERROR.Printf("token: %v", err)
			}
		} else if err = session(ctx, token); err != nil {
			log.ERROR.Println(err)
		} else if time.Since(start) >= minSession {
			bo.Reset()
			continue
		}

		select {
		case <-ctx.Done():
		case <-time.After(bo.NextBackOff()):
		}
	}
}

// Session holds a connection until deadline or ctx is done, or until an error arrives on errC
func Session(ctx context.Context, cfg autopaho.ClientConfig, timeout time.Duration, deadline time.Time, errC <-chan error) error {
	cm, err := Connect(ctx, cfg, timeout)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = cm.Disconnect(context.Background()) }()

	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	select {
	case err := <-errC:
		return err
	case <-ctx.Done():
		return nil
	}
}
