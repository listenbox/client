package syncengine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// sourceError is YouTube's refusal to send part of a video.
type sourceError struct {
	status int
	answer string
}

func sourceRefusal(response *http.Response) error {
	return &sourceError{status: response.StatusCode, answer: responseError(response).Error()}
}

func (e *sourceError) Error() string { return "download source: " + e.answer }

// storageError is storage's refusal of an upload. It is not an HTTPError: those
// are the Listenbox API's answers, which can sign a person out or stop a sync.
type storageError struct {
	status int
	answer string
}

func (e *storageError) Error() string { return "upload source part: " + e.answer }

// temporary is whether YouTube or storage, having refused a transfer with status,
// may take the same request a moment later.
func temporary(status int) bool {
	return status >= http.StatusInternalServerError ||
		status == http.StatusRequestTimeout || status == http.StatusTooManyRequests
}

// Explain words a failure for the person who reads it: one sentence that says
// what happened and what to do. The error itself, with its HTTP status, the
// API's message to clients and its chain of causes, belongs in the log.
func Explain(err error) string {
	var transfers *TransfersFailedError
	var response *HTTPError
	var source *sourceError
	var storage *storageError
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errPackageRefused):
		return errPackageRefused.Error()
	case errors.Is(err, context.Canceled):
		return "Stopped before it finished."
	case errors.Is(err, ErrUploadStalled):
		return "The transfer stalled. Sync again to pick up where it stopped."
	case errors.As(err, &transfers):
		if len(transfers.failures) == 1 {
			return "1 episode couldn't sync."
		}
		return fmt.Sprintf("%d episodes couldn't sync.", len(transfers.failures))
	case errors.As(err, &response):
		return explainResponse(response)
	case errors.As(err, &source):
		return "YouTube stopped sending this video. Sync again later."
	case errors.As(err, &storage):
		return "The upload didn't go through. Sync again to resume it."
	case ConnectionLost(err):
		return "Couldn't connect. Check your internet connection and sync again."
	default:
		return Redact(err.Error())
	}
}

// explainResponse words an answer of the Listenbox API. Its messages for
// plans, permissions, missing podcasts and conflicts are written for people;
// those for malformed requests and its own failures are not.
func explainResponse(response *HTTPError) string {
	switch {
	case response.Status >= http.StatusInternalServerError:
		return "Listenbox isn't answering right now. Sync again in a few minutes."
	case response.Status == http.StatusTooManyRequests:
		return "Listenbox is busy. Sync again in a few minutes."
	case response.Status == http.StatusForbidden:
		return "Your account can't change this podcast."
	case response.Status == http.StatusBadRequest, response.Status == http.StatusUnprocessableEntity:
		return "Listenbox couldn't accept this. Sync again, and if it keeps failing, contact support."
	default:
		return response.Message
	}
}
