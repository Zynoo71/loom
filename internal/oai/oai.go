// Package oai holds what OpenAI-protocol endpoints share: JSON responses and the error format.
package oai

import (
	"encoding/json"
	"net/http"
)

func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(payload)
}

type ErrorBody struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Code    string  `json:"code,omitempty"`
	Param   *string `json:"param"`
}

func WriteError(w http.ResponseWriter, status int, errorType, code, message string) {
	WriteJSON(w, status, map[string]ErrorBody{"error": {Message: message, Type: errorType, Code: code}})
}

func WriteParamError(w http.ResponseWriter, status int, errorType, code, param, message string) {
	WriteJSON(w, status, map[string]ErrorBody{"error": {Message: message, Type: errorType, Code: code, Param: &param}})
}

func ErrorTypeFor(status int) string {
	switch {
	case status == http.StatusUnauthorized:
		return "authentication_error"
	case status == http.StatusForbidden:
		return "permission_error"
	case status == http.StatusNotFound:
		return "not_found_error"
	case status == http.StatusTooManyRequests:
		return "rate_limit_error"
	case status >= http.StatusInternalServerError:
		return "upstream_error"
	}
	return "invalid_request_error"
}
