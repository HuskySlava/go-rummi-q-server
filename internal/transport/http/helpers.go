package transport

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"unicode/utf8"
)

const maxBodyBytes = 4 << 10

// Error codes from docs/PROTOCOL.md.
const (
	codeBadRequest   = "bad_request"
	codeUnauthorized = "unauthorized"
	codeNotFound     = "not_found"
	codeRateLimited  = "rate_limited"
	codeInternal     = "internal"
)

type errorResponse struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"` // only for invalid_play
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// This only fails if the client is gone.
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorResponse{Error: errorBody{Code: code, Message: message}})
}

// writeInternal logs the cause and tells the client nothing about it.
func writeInternal(w http.ResponseWriter, logger *slog.Logger, action string, err error) {
	logger.Error("Failed to "+action, "error", err)
	writeSomethingWrong(w)
}

// writeSomethingWrong is the answer to every internal error.
func writeSomethingWrong(w http.ResponseWriter) {
	writeError(w, http.StatusInternalServerError, codeInternal, "Something went wrong.")
}

// decodeJSON reads the request body into dest. If it can't, it writes the error
// response and returns false. Every failure is a 400: the protocol ties
// bad_request to that status and has no code for 413 or 415.
func decodeJSON(w http.ResponseWriter, r *http.Request, dest any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusBadRequest, codeBadRequest, "The content type must be application/json.")
		return false
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		message := "The request body can't be read."
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			message = "The request body is too large."
		}
		writeError(w, http.StatusBadRequest, codeBadRequest, message)
		return false
	}

	// encoding/json silently replaces invalid UTF-8, so check it first.
	if !utf8.Valid(body) {
		writeError(w, http.StatusBadRequest, codeBadRequest, "The request body is not valid UTF-8.")
		return false
	}
	if err := json.Unmarshal(body, dest); err != nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, "The request body is not valid JSON for this request.")
		return false
	}
	return true
}
