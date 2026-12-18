// Package httpx contains the HTTP server, JSON helpers and shared middleware.
package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// maxBodyBytes caps request bodies to protect the server from oversized payloads.
const maxBodyBytes = 1 << 20 // 1 MiB

// Err is an error that maps to a specific HTTP status and a client-safe message.
type Err struct {
	Status  int
	Message string
}

func (e *Err) Error() string { return fmt.Sprintf("%d: %s", e.Status, e.Message) }

func BadRequest(msg string) *Err   { return &Err{http.StatusBadRequest, msg} }
func Unauthorized(msg string) *Err { return &Err{http.StatusUnauthorized, msg} }
func Forbidden(msg string) *Err    { return &Err{http.StatusForbidden, msg} }
func NotFound(msg string) *Err     { return &Err{http.StatusNotFound, msg} }
func Conflict(msg string) *Err     { return &Err{http.StatusConflict, msg} }

type errorBody struct {
	Error string `json:"error"`
}

// JSON writes v as a JSON response with the given status.
func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false) // API responses are not HTML; keep '<', '>' and '&' readable
		_ = enc.Encode(v)
	}
}

// Error writes a JSON error body.
func Error(w http.ResponseWriter, status int, msg string) {
	JSON(w, status, errorBody{Error: msg})
}

// Fail writes err to the client. *Err values keep their status and message;
// anything else is logged and returned as a generic 500 so internals never leak.
func Fail(w http.ResponseWriter, r *http.Request, err error) {
	var e *Err
	if errors.As(err, &e) {
		Error(w, e.Status, e.Message)
		return
	}
	LoggerFrom(r.Context()).Error("internal error", "err", err)
	Error(w, http.StatusInternalServerError, "internal server error")
}

// Decode reads a single JSON object into dst, rejecting unknown fields,
// trailing data and bodies larger than maxBodyBytes.
func Decode(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		switch {
		case errors.As(err, &maxErr):
			return BadRequest("request body too large")
		case errors.Is(err, io.EOF):
			return BadRequest("request body is empty")
		default:
			return BadRequest("invalid JSON: " + err.Error())
		}
	}
	if dec.More() {
		return BadRequest("request body must contain a single JSON object")
	}
	return nil
}
