package mcp

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

const (
	// ProtocolVersion is the MCP Streamable HTTP / JSON-RPC protocol version supported by this server.
	ProtocolVersion = "2025-03-26"
	ServerName      = "xworktech-content-mcp"
	ServerVersion   = "1.0.0"
)

// JSON-RPC 2.0 standard error codes and MCP-specific codes.
const (
	ErrCodeParse          = -32700
	ErrCodeInvalidRequest = -32600
	ErrCodeMethodNotFound = -32601
	ErrCodeInvalidParams  = -32602
	ErrCodeInternal       = -32603
	ErrCodeUnauthorized   = -32001
	ErrCodeForbidden      = -32003
)

type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type RPCResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *RPCError `json:"error,omitempty"`
}

type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type ToolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint,omitempty"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations ToolAnnotations `json:"annotations"`
}

type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type CallToolResult struct {
	Content           []ContentBlock `json:"content"`
	StructuredContent any            `json:"structuredContent,omitempty"`
	IsError           bool           `json:"isError,omitempty"`
}

type ToolHandler func(ctx context.Context, args json.RawMessage) (any, error)

type RegisteredTool struct {
	Definition ToolDefinition
	Write      bool
	Handler    ToolHandler
}

type Server struct {
	cfg      Config
	tools    map[string]RegisteredTool
	toolList []string
}

type AuthContext struct {
	BearerToken string
	IsHTTP      bool
}

type authContextKey struct{}

func withAuthContext(ctx context.Context, auth AuthContext) context.Context {
	return context.WithValue(ctx, authContextKey{}, auth)
}

func authFromContext(ctx context.Context) AuthContext {
	if v, ok := ctx.Value(authContextKey{}).(AuthContext); ok {
		return v
	}
	return AuthContext{}
}

func (s *Server) registerTool(def ToolDefinition, write bool, handler ToolHandler) {
	if s.tools == nil {
		s.tools = make(map[string]RegisteredTool)
	}
	s.tools[def.Name] = RegisteredTool{
		Definition: def,
		Write:      write,
		Handler:    handler,
	}
	if !slices.Contains(s.toolList, def.Name) {
		s.toolList = append(s.toolList, def.Name)
	}
}

func (s *Server) visibleTools(auth AuthContext) []ToolDefinition {
	allowWrite := s.canWrite(auth)
	out := make([]ToolDefinition, 0, len(s.toolList))
	for _, name := range s.toolList {
		t := s.tools[name]
		if t.Write && !allowWrite {
			continue
		}
		out = append(out, t.Definition)
	}
	return out
}

func (s *Server) canRead(auth AuthContext) bool {
	if !auth.IsHTTP {
		return true
	}
	if strings.TrimSpace(s.cfg.ReadToken) == "" {
		return true
	}
	if tokenMatches(auth.BearerToken, s.cfg.ReadToken) {
		return true
	}
	// A valid write token also authorizes read operations.
	if strings.TrimSpace(s.cfg.WriteToken) != "" && tokenMatches(auth.BearerToken, s.cfg.WriteToken) {
		return true
	}
	return false
}

func (s *Server) canWrite(auth AuthContext) bool {
	if s.cfg.ReadOnly {
		return false
	}
	if !auth.IsHTTP {
		return true
	}
	if strings.TrimSpace(s.cfg.WriteToken) != "" {
		return tokenMatches(auth.BearerToken, s.cfg.WriteToken)
	}
	return s.cfg.AllowInsecureLocalWrite
}

func tokenMatches(provided, expected string) bool {
	if provided == "" || expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

// HandleRPC processes a single JSON-RPC 2.0 MCP message.
// For notifications (no ID), returns (nil, nil).
func (s *Server) HandleRPC(ctx context.Context, req RPCRequest) *RPCResponse {
	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
		return errorResponse(req.ID, ErrCodeInvalidRequest, "jsonrpc must be 2.0", nil)
	}
	if strings.TrimSpace(req.Method) == "" {
		return errorResponse(req.ID, ErrCodeInvalidRequest, "method is required", nil)
	}

	auth := authFromContext(ctx)
	if !s.canRead(auth) {
		return errorResponse(req.ID, ErrCodeUnauthorized, "unauthorized: valid bearer token required", nil)
	}

	// JSON-RPC notifications have no ID and expect no response body.
	if req.ID == nil && strings.HasPrefix(req.Method, "notifications/") {
		return nil
	}

	switch req.Method {
	case "initialize":
		mode := "read-write"
		if s.cfg.ReadOnly || !s.canWrite(auth) {
			mode = "read-only"
		}
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": ProtocolVersion,
				"capabilities": map[string]any{
					"tools": map[string]any{
						"listChanged": false,
					},
				},
				"serverInfo": map[string]any{
					"name":    ServerName,
					"version": ServerVersion,
				},
				"instructions": fmt.Sprintf(
					"XWorkTech Content MCP Server (mode=%s). Use plan_content_change and dry_run before mutating repository files.",
					mode,
				),
			},
		}

	case "ping":
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}

	case "tools/list":
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": s.visibleTools(auth),
			},
		}

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return errorResponse(req.ID, ErrCodeInvalidParams, "invalid tools/call params: "+err.Error(), nil)
		}
		if strings.TrimSpace(params.Name) == "" {
			return errorResponse(req.ID, ErrCodeInvalidParams, "tool name is required", nil)
		}
		tool, ok := s.tools[params.Name]
		if !ok {
			return errorResponse(req.ID, ErrCodeMethodNotFound, fmt.Sprintf("unknown tool %q", params.Name), nil)
		}
		if tool.Write {
			if s.cfg.ReadOnly {
				return errorResponse(req.ID, ErrCodeForbidden, fmt.Sprintf("tool %q is disabled in read-only mode", params.Name), nil)
			}
			if !s.canWrite(auth) {
				msg := fmt.Sprintf("tool %q requires write authorization (configure Authorization: Bearer <CONTENT_MCP_WRITE_TOKEN>)", params.Name)
				if auth.IsHTTP && strings.TrimSpace(s.cfg.WriteToken) == "" {
					msg = fmt.Sprintf("tool %q is blocked: HTTP write operations require CONTENT_MCP_WRITE_TOKEN (or --allow-insecure-local-write for local dev)", params.Name)
				}
				return errorResponse(req.ID, ErrCodeForbidden, msg, nil)
			}
		}
		args := params.Arguments
		if len(args) == 0 {
			args = json.RawMessage("{}")
		}
		data, err := tool.Handler(ctx, args)
		if err != nil {
			return &RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: CallToolResult{
					Content: []ContentBlock{{Type: "text", Text: err.Error()}},
					IsError: true,
				},
			}
		}
		pretty, marshalErr := json.MarshalIndent(data, "", "  ")
		if marshalErr != nil {
			return errorResponse(req.ID, ErrCodeInternal, "marshal tool result: "+marshalErr.Error(), nil)
		}
		return &RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: CallToolResult{
				Content:           []ContentBlock{{Type: "text", Text: string(pretty)}},
				StructuredContent: data,
			},
		}

	default:
		return errorResponse(req.ID, ErrCodeMethodNotFound, fmt.Sprintf("unsupported method %q", req.Method), nil)
	}
}

func errorResponse(id any, code int, message string, data any) *RPCResponse {
	return &RPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &RPCError{
			Code:    code,
			Message: message,
			Data:    data,
		},
	}
}

// ServeStdio serves newline-delimited JSON-RPC 2.0 MCP messages over r/w.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	// Allow large markdown payloads up to 16 MB per JSON-RPC message.
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	enc := json.NewEncoder(w)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req RPCRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			if encErr := enc.Encode(errorResponse(nil, ErrCodeParse, "parse error: "+err.Error(), nil)); encErr != nil {
				return encErr
			}
			continue
		}
		resp := s.HandleRPC(ctx, req)
		if resp == nil {
			continue
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// ServerCard returns metadata suitable for /.well-known/mcp/server-card.json.
func (s *Server) ServerCard(endpoint string) map[string]any {
	mode := "read-write"
	if s.cfg.ReadOnly {
		mode = "read-only"
	}
	readOnlyTools := s.visibleTools(AuthContext{IsHTTP: true})
	toolNames := make([]string, 0, len(readOnlyTools))
	for _, t := range readOnlyTools {
		toolNames = append(toolNames, t.Name)
	}
	return map[string]any{
		"serverInfo": map[string]any{
			"name":    ServerName,
			"version": ServerVersion,
		},
		"protocolVersion": ProtocolVersion,
		"transport":       "streamable-http",
		"endpoint":        endpoint,
		"mode":            mode,
		"authentication": map[string]any{
			"read":  authRequirement(s.cfg.ReadToken),
			"write": writeAuthRequirement(s.cfg),
		},
		"tools": toolNames,
	}
}

func authRequirement(token string) string {
	if strings.TrimSpace(token) != "" {
		return "bearer"
	}
	return "none"
}

func writeAuthRequirement(cfg Config) string {
	if cfg.ReadOnly {
		return "disabled"
	}
	if strings.TrimSpace(cfg.WriteToken) != "" {
		return "bearer"
	}
	if cfg.AllowInsecureLocalWrite {
		return "insecure-local"
	}
	return "disabled-until-token-configured"
}

// HTTPHandler returns an http.Handler implementing Streamable HTTP MCP on /mcp,
// discovery at /.well-known/mcp/server-card.json, and health checks at /healthz.
func (s *Server) HTTPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mode := "read-write"
		if s.cfg.ReadOnly {
			mode = "read-only"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"service": ServerName,
			"version": ServerVersion,
			"mode":    mode,
		})
	})

	mux.HandleFunc("/.well-known/mcp/server-card.json", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, http.StatusOK, s.ServerCard("/mcp"))
	})

	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, s.ServerCard("/mcp"))
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, POST, OPTIONS")
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse(nil, ErrCodeInvalidRequest, "method not allowed", nil))
			return
		}

		body, err := io.ReadAll(io.LimitReader(r.Body, 16*1024*1024))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse(nil, ErrCodeParse, "failed to read body: "+err.Error(), nil))
			return
		}
		var req RPCRequest
		if err := json.Unmarshal(body, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse(nil, ErrCodeParse, "invalid JSON: "+err.Error(), nil))
			return
		}

		ctx := withAuthContext(r.Context(), AuthContext{
			BearerToken: extractBearerToken(r.Header.Get("Authorization")),
			IsHTTP:      true,
		})
		resp := s.HandleRPC(ctx, req)
		if resp == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		status := http.StatusOK
		if resp.Error != nil {
			switch resp.Error.Code {
			case ErrCodeUnauthorized:
				status = http.StatusUnauthorized
			case ErrCodeForbidden:
				status = http.StatusForbidden
			}
		}
		w.Header().Set("MCP-Protocol-Version", ProtocolVersion)
		writeJSON(w, status, resp)
	})

	return mux
}

func extractBearerToken(header string) string {
	header = strings.TrimSpace(header)
	if len(header) > 7 && strings.EqualFold(header[:7], "Bearer ") {
		return strings.TrimSpace(header[7:])
	}
	return ""
}

func setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept, Authorization, Mcp-Session-Id, MCP-Protocol-Version")
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
