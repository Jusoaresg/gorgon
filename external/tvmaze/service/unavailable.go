package service

import (
	"errors"
	"net/http"

	"github.com/jusoaresg/gorgon/pkg/services"
)

// UnavailableMessage is what the user reads when TVMaze is down.
const UnavailableMessage = "TVMaze is not responding right now. Your shows and downloads keep working. Try again in a few minutes."

// ErrShowNotFound means the show no longer exists on TVMaze.
var ErrShowNotFound = errors.New("show not found on TVMaze")

// UnavailableError means TVMaze could not answer, even after trying again.
type UnavailableError struct {
	Err error
}

func (e *UnavailableError) Error() string { return "TVMaze is unavailable: " + e.Err.Error() }
func (e *UnavailableError) Unwrap() error { return e.Err }

// IsUnavailable reports whether err happened because TVMaze is down or unreachable.
func IsUnavailable(err error) bool {
	var unavailable *UnavailableError
	return errors.As(err, &unavailable)
}

// UserMessage explains a failed TVMaze request without technical details.
func UserMessage(err error, fallback string) string {
	if IsUnavailable(err) {
		return UnavailableMessage
	}
	return fallback
}

// isTemporary reports whether the same request may work later. Without an API error there was
// no answer at all, such as a timeout or a connection failure.
func isTemporary(err error) bool {
	var apiErr *services.APIError
	if !errors.As(err, &apiErr) {
		return true
	}
	return apiErr.StatusCode == http.StatusTooManyRequests || apiErr.StatusCode >= http.StatusInternalServerError
}
