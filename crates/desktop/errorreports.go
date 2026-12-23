package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	s "github.com/listenbox/client/crates/sync-engine"
	kaput "github.com/meoyawn/kaput/sdk/go"
)

const (
	// transferPlace files every failed transfer together, by the type of what failed it.
	transferPlace = "sync: transfer"
	// packagingPlace files every episode a GPU failed to package together.
	packagingPlace = "sync: GPU packaging"
	// crashFile keeps what the Go runtime prints as the app dies, for the next launch to report.
	crashFile = "crash.log"
	// quitReportingTimeout is the longest quitting waits for reports still on their way.
	quitReportingTimeout = 2 * time.Second
	// showingCaller skips runtime.Callers, showingPlace, errorReporter.shown and Workspace.showError, to whoever
	// showed the error.
	showingCaller = 4
)

// errorReporter tells the kaput server the config names about the errors the app shows, the transfers that fail and
// the crashes it dies of. A nil errorReporter reports nothing, as when the config names no kaput server.
type errorReporter struct{ kaput *kaput.Kaput }

func newErrorReporter(client *s.Client) *errorReporter {
	if client.Config.KaputOrigin == "" {
		return nil
	}
	server, err := url.Parse(client.Config.KaputOrigin)
	if err != nil {
		slog.Warn("kaput origin unusable", "error", err)
		return nil
	}
	r := &errorReporter{kaput.New(server, kaput.Options{
		Source:  "desktop",
		Version: s.BuildVersion(),
		Build:   s.SourceCommit,
		System:  runtime.GOOS + "/" + runtime.GOARCH,
	})}
	client.Engine.TransferFailed = func(err error) { r.report(err, transferPlace) }
	// A graphics driver that fails one episode fails them all: once a run is enough.
	var once sync.Once
	client.Engine.GPUFailed = func(err error) { once.Do(func() { r.report(err, packagingPlace) }) }
	return r
}

// keepCrashes reports the crash the last run died of, and keeps this run's in the profile.
func (r *errorReporter) keepCrashes(directory string) {
	if r == nil {
		return
	}
	if err := r.kaput.CrashOutput(filepath.Join(directory, crashFile)); err != nil {
		slog.Warn("crash output unavailable", "error", err)
	}
}

// shown reports an error the app shows, filed by the part of the app that showed it.
func (r *errorReporter) shown(err error) {
	if r == nil {
		return
	}
	r.report(err, showingPlace())
}

func (r *errorReporter) report(err error, place string) {
	details, ok := reportable(err)
	if !ok {
		return
	}
	details.Place = place
	r.kaput.Report(err, details)
}

// shutdown sends what waits, giving up soon: quitting never waits on a server the computer can't reach.
func (r *errorReporter) shutdown() {
	if r == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), quitReportingTimeout)
	defer cancel()
	r.kaput.Shutdown(ctx)
}

// reportable says whether an error is the app's to report, and how. Cancellations, sign-in, plans, YouTube's limits
// and a network the computer can't reach are the user's situation, not faults; transfers were reported as they
// failed. Listenbox's own answers are told by their status alone, since their text may quote the user's podcasts.
func reportable(err error) (kaput.Details, bool) {
	var (
		failures *s.TransfersFailedError
		network  net.Error
		answer   *s.HTTPError
	)
	switch {
	case err == nil,
		errors.Is(err, context.Canceled),
		errors.Is(err, context.DeadlineExceeded),
		errors.Is(err, s.ErrAuthentication),
		errors.Is(err, s.ErrSignInRequired),
		errors.Is(err, s.ErrRateLimited),
		errors.Is(err, s.ErrSyncStopped),
		errors.As(err, &failures),
		errors.As(err, &network):
		return kaput.Details{}, false
	case errors.As(err, &answer):
		switch answer.Status {
		case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusTooManyRequests:
			return kaput.Details{}, false
		}
		return kaput.Details{Type: "HTTPError", Message: fmt.Sprintf("HTTP %d", answer.Status)}, true
	}
	return kaput.Details{}, true
}

// showingPlace names the function that asked the workspace to show an error, such as "Workspace.reload".
func showingPlace() string {
	callers := make([]uintptr, 1)
	if runtime.Callers(showingCaller, callers) == 0 {
		return "desktop"
	}
	frame, _ := runtime.CallersFrames(callers).Next()
	name := strings.TrimPrefix(frame.Function, "main.")
	return "desktop: " + strings.NewReplacer("(*", "", ")", "").Replace(name)
}
