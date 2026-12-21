// Package httpapi contains the HTTP boundary shared by both subtitle plugins.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// Response is the public plugin API envelope.
type Response struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
	Data    any    `json:"data,omitempty"`
}

// JSON encodes before committing response headers.
func JSON(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		http.Error(w, "response encoding failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if _, err := w.Write(data); err != nil {
		return
	} // The client disconnected.
}

// OK writes a successful operation.
func OK(w http.ResponseWriter, value any) {
	JSON(w, http.StatusOK, Response{Success: true, Data: value})
}

// Error writes a user-visible failure.
func Error(w http.ResponseWriter, status int, err error) {
	JSON(w, status, Response{Message: err.Error()})
}

// Decode accepts one JSON value within the endpoint body limit.
func Decode(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("请求体只能包含一个 JSON 值")
	}
	return nil
}
