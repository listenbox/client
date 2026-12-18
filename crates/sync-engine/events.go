package syncengine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Events struct {
	api   *API
	ctx   context.Context //nolint:containedctx // Reopening the stream keeps its caller's deadline.
	path  string
	body  io.ReadCloser
	lines *bufio.Scanner
}

const (
	initialEventBuffer = 4096
	maximumEventSize   = 1 << 20
	// Every event stream is a GET that replays the current state of durable
	// work, so a stream that ends before its terminal event is opened again:
	// an API restart ends them all. Reopening backs off from the first delay
	// up to the longest, and gives up after this many streams in a row end
	// with no event.
	maximumEventReconnects = 10
	firstReconnectDelay    = 250 * time.Millisecond
	longestReconnectDelay  = 5 * time.Second
)

var errEventStreamEnded = errors.New("event stream ended before a terminal event")

func (api *API) Events(ctx context.Context, path string) (*Events, error) {
	events := &Events{api: api, ctx: ctx, path: path}
	if err := events.open(); err != nil {
		return nil, err
	}
	return events, nil
}

func (events *Events) Close() error { return events.body.Close() }

func (events *Events) Next() (map[string]any, error) {
	var err error
	for attempt := range maximumEventReconnects + 1 {
		if attempt > 0 {
			if err = events.reopen(attempt); err != nil {
				if errors.Is(err, errEventStreamEnded) {
					continue
				}
				return nil, err
			}
		}
		var event map[string]any
		if event, err = events.read(); !errors.Is(err, errEventStreamEnded) {
			return event, err
		}
	}
	return nil, err
}

func (events *Events) open() error {
	request, err := http.NewRequestWithContext(
		events.ctx,
		http.MethodGet,
		events.api.Config.APIOrigin+events.path,
		nil,
	)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "text/event-stream")
	if events.api.Credential != "" {
		request.Header.Set("Authorization", "Bearer "+events.api.Credential)
	}
	// A stream lasts as long as the work it follows, such as processing a
	// long video, so it uses the client without a whole-request timeout.
	response, err := events.api.send(events.api.UploadHTTP, request)
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return responseError(response)
	}
	if !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		response.Body.Close()
		return errors.New("expected an event stream")
	}
	events.body = response.Body
	events.lines = bufio.NewScanner(response.Body)
	events.lines.Buffer(make([]byte, initialEventBuffer), maximumEventSize)
	return nil
}

func (events *Events) reopen(attempt int) error {
	events.body.Close()
	delay := min(firstReconnectDelay<<(attempt-1), longestReconnectDelay)
	select {
	case <-events.ctx.Done():
		return events.ctx.Err()
	case <-events.api.Clock.After(delay):
	}
	err := events.open()
	if _, refused := errors.AsType[*HTTPError](err); err == nil || refused ||
		events.ctx.Err() != nil {
		return err
	}
	return fmt.Errorf("%w: %w", errEventStreamEnded, err)
}

func (events *Events) read() (map[string]any, error) {
	var data strings.Builder
	for events.lines.Scan() {
		line := strings.TrimSuffix(events.lines.Text(), "\r")
		if line == "" && data.Len() > 0 {
			var value map[string]any
			err := json.Unmarshal([]byte(data.String()), &value)
			return value, err
		}
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(value, " "))
			if data.Len() > maximumEventSize {
				return nil, errors.New("event exceeds size limit")
			}
		}
	}
	err := events.lines.Err()
	if err == nil {
		return nil, errEventStreamEnded
	}
	if errors.Is(err, bufio.ErrTooLong) || events.ctx.Err() != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%w: %w", errEventStreamEnded, err)
}

func EventString(event map[string]any, key string) (string, error) {
	value, ok := event[key].(string)
	if !ok || value == "" {
		return "", fmt.Errorf("response missing %s", key)
	}
	return value, nil
}
