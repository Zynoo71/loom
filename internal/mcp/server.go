// Package mcp serves the media line as MCP tools over Streamable HTTP: POST only, one JSON answer, no sessions.
package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/Zynoo71/loom/internal/media"
	"github.com/Zynoo71/loom/internal/oai"
	"github.com/Zynoo71/loom/internal/provider"
)

var protocolVersionsNewestFirst = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

const maxRequestBodyBytes = 256 << 20

const upstreamTimeout = 15 * time.Minute

const jsonRPCVersion = "2.0"

const (
	parseErrorCode     = -32700
	invalidRequestCode = -32600
	methodNotFoundCode = -32601
	invalidParamsCode  = -32602
)

type Server struct {
	Media             *media.Handler
	Catalog           func() *provider.Catalog
	DefaultOutputDir  string
	Version           string
	IsFromThisMachine func(*http.Request) bool
	Log               *slog.Logger
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

type caller struct {
	userAgent       string
	mayNameItsFiles bool
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if reason := whyCrossOrigin(r); reason != "" {
		oai.WriteError(w, http.StatusForbidden, "permission_error", "cross_origin", reason)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBodyBytes))
	if err != nil {
		writeRPC(w, rpcResponse{Error: &rpcError{Code: parseErrorCode, Message: "reading the request: " + err.Error()}})
		return
	}
	var request rpcRequest
	if err := json.Unmarshal(body, &request); err != nil {
		writeRPC(w, rpcResponse{Error: &rpcError{Code: parseErrorCode, Message: "the request is not one JSON-RPC message (batches are not supported): " + err.Error()}})
		return
	}
	if isNotificationOrAnswer := request.ID == nil; isNotificationOrAnswer {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result, err := s.answer(r, request)
	response := rpcResponse{ID: request.ID, Result: result}
	if err != nil {
		var asRPCError *rpcError
		if !errors.As(err, &asRPCError) {
			asRPCError = &rpcError{Code: invalidParamsCode, Message: err.Error()}
		}
		response = rpcResponse{ID: request.ID, Error: asRPCError}
	}
	writeRPC(w, response)
}

func (s *Server) answer(r *http.Request, request rpcRequest) (any, error) {
	switch request.Method {
	case "initialize":
		return s.initialize(request.Params)
	case "ping":
		return struct{}{}, nil
	case "tools/list":
		return map[string]any{"tools": s.tools()}, nil
	case "tools/call":
		var call struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(request.Params, &call); err != nil {
			return nil, &rpcError{Code: invalidParamsCode, Message: "tools/call params: " + err.Error()}
		}
		return s.callTool(r.Context(), caller{userAgent: r.UserAgent(), mayNameItsFiles: s.IsFromThisMachine(r)}, call.Name, call.Arguments)
	}
	return nil, &rpcError{Code: methodNotFoundCode, Message: fmt.Sprintf("method %q is not supported; Loom serves tools only", request.Method)}
}

func (s *Server) initialize(params json.RawMessage) (any, error) {
	var hello struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := json.Unmarshal(params, &hello); err != nil {
		return nil, &rpcError{Code: invalidParamsCode, Message: "initialize params: " + err.Error()}
	}
	protocolVersion := protocolVersionsNewestFirst[0]
	if slices.Contains(protocolVersionsNewestFirst, hello.ProtocolVersion) {
		protocolVersion = hello.ProtocolVersion
	}
	return map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]any{"name": "loom", "title": "Loom", "version": s.Version},
		"instructions":    serverInstructions,
	}, nil
}

const serverInstructions = "Loom generates images and videos with the models configured in it. Images come back " +
	"at once as saved files; a video is a task: submit it with generate_video, then call get_video_task every " +
	"30 seconds or so until it has succeeded or failed. Each generation is paid for, and goes on when a call " +
	"times out: do not send one again because it was slow; look in Loom's media directory first."

// MCP requires refusing a page of another origin.
func whyCrossOrigin(r *http.Request) string {
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "http://"+r.Host || origin == "https://"+r.Host {
		return ""
	}
	return "refused a request from the web page at " + origin
}

func writeRPC(w http.ResponseWriter, response rpcResponse) {
	response.JSONRPC = jsonRPCVersion
	if response.ID == nil {
		response.ID = json.RawMessage("null")
	}
	oai.WriteJSON(w, http.StatusOK, response)
}
