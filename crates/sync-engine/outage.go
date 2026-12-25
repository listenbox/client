package syncengine

// A connection is often lost for seconds: a VPN reconnects, Wi-Fi changes
// networks, a laptop wakes before its network does. Work nobody is watching,
// such as an hourly sync, waits such an outage out instead of failing.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"time"

	"github.com/jonboulle/clockwork"
)

// outageAttempts is how often work that loses its connection is tried. The
// waits between them double from a second, so they last two minutes in all.
const outageAttempts = 8

// ConnectionLost says that err is a connection that could not be made, broke
// off or went silent, rather than an answer. Transfers that failed for it are
// not: each has already waited.
func ConnectionLost(err error) bool {
	var transfers *TransfersFailedError
	if errors.Is(err, context.Canceled) || errors.As(err, &transfers) {
		return false
	}
	var network net.Error
	return errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// retryDelay is the wait after a failed attempt, counted from 1.
func retryDelay(attempt int) time.Duration { return time.Second << uint(attempt-1) }

// outlastOutage runs work again while it loses its connection.
func outlastOutage(ctx context.Context, clock clockwork.Clock, work func() error) error {
	for attempt := 1; ; attempt++ {
		err := work()
		if ctx.Err() != nil || attempt == outageAttempts || !ConnectionLost(err) {
			return err
		}
		slog.Info("connection lost, trying again", "after", retryDelay(attempt).String(), "error", Redact(err.Error()))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-clock.After(retryDelay(attempt)):
		}
	}
}
