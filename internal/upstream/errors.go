package upstream

import (
	"encoding/json"
	"net/http"
	"strings"
)

const maxRawErrorBytes = 300

// ErrorMessage reads an upstream's error body in any of the common shapes ({"error": {"message", "type",
// "code"}}, {"error": "…"}, {"message": "…"} and Cloudflare's {"errors": [{"code", "message"}]}), falling back to
// the start of the body or the status text.
func ErrorMessage(status int, body []byte) (message, errorType, code string) {
	var envelope struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Errors  []struct {
			Code    json.RawMessage `json:"code"`
			Message string          `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &envelope) == nil {
		var errorObject struct {
			Message string          `json:"message"`
			Type    string          `json:"type"`
			Code    json.RawMessage `json:"code"`
		}
		var errorText string
		switch {
		case json.Unmarshal(envelope.Error, &errorObject) == nil && errorObject.Message != "":
			message, errorType, code = errorObject.Message, errorObject.Type, stringOrDigits(errorObject.Code)
		case json.Unmarshal(envelope.Error, &errorText) == nil && errorText != "":
			message = errorText
		case len(envelope.Errors) > 0 && envelope.Errors[0].Message != "":
			message, code = envelope.Errors[0].Message, strings.Trim(string(envelope.Errors[0].Code), `"`)
		default:
			message = envelope.Message
		}
	}
	if message == "" {
		message = strings.TrimSpace(string(body))
		if len(message) > maxRawErrorBytes {
			message = message[:maxRawErrorBytes] + "…"
		}
	}
	if message == "" {
		message = http.StatusText(status)
	}
	return message, errorType, code
}

func stringOrDigits(rawCode json.RawMessage) string {
	var code string
	if json.Unmarshal(rawCode, &code) != nil && len(rawCode) > 0 && string(rawCode) != "null" {
		return string(rawCode)
	}
	return code
}
