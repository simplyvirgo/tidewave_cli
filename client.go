package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultHTTPTimeout = 60 * time.Second
	maxResponseBytes   = 10 * 1024 * 1024 // 10 MB
	maxErrorBodyBytes  = 4 * 1024
)

func resolveServerURL(host, port, path string) string {
	if host == "" {
		host = os.Getenv("TIDEWAVE_HOST")
		if host == "" {
			host = "localhost"
		}
	}
	if port == "" {
		port = os.Getenv("TIDEWAVE_PORT")
		if port == "" {
			port = "4000"
		}
	}
	if path == "" {
		path = os.Getenv("TIDEWAVE_PATH")
		if path == "" {
			path = "/tidewave/mcp"
		}
	}
	return fmt.Sprintf("http://%s:%s%s", host, port, path)
}

// RPCError is a JSON-RPC error returned by the Tidewave server.
type RPCError struct {
	HTTPStatus int
	Code       int
	Message    string
	ToolName   string // from error.data.name, when present
}

func (e *RPCError) Error() string {
	switch {
	case e.Code == -32601 && e.ToolName != "":
		return fmt.Sprintf("tool %q is not available on this Tidewave server (run `tidewave_cli tools` to list available tools)", e.ToolName)
	case e.Code == -32602:
		return fmt.Sprintf("%s (rpc error %d; run `tidewave_cli tools` to see the tool's parameters)", e.Message, e.Code)
	default:
		return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message)
	}
}

// HTTPError is a non-JSON-RPC HTTP failure, such as Tidewave's plain-text 403s.
type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("server returned HTTP %d", e.Status)
	}
	return fmt.Sprintf("server returned HTTP %d: %s", e.Status, e.Body)
}

// ToolResult is the result of an MCP tools/call.
type ToolResult struct {
	Content []json.RawMessage `json:"content"`
	IsError bool              `json:"isError"`
	// Raw is the full JSON-RPC result object, as returned by the server.
	Raw json.RawMessage `json:"-"`
}

// Text joins all text content. Non-text content (images, resources) is
// replaced with a placeholder so it is never silently dropped.
func (r *ToolResult) Text() string {
	var parts []string
	for _, raw := range r.Content {
		var c struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			MimeType string `json:"mimeType"`
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			parts = append(parts, string(raw))
			continue
		}
		if c.Type == "text" {
			if c.Text != "" {
				parts = append(parts, c.Text)
			}
			continue
		}
		desc := c.Type
		if c.MimeType != "" {
			desc += ", " + c.MimeType
		}
		parts = append(parts, fmt.Sprintf("[%s content not shown; use `tidewave_cli call --raw` to see it]", desc))
	}
	return strings.Join(parts, "\n")
}

// newHTTPClient is a variable so tests can observe the timeout used.
var newHTTPClient = func(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}

// Request performs a JSON-RPC request and returns the raw result.
func Request(serverURL, method string, params map[string]any, timeout time.Duration) (json.RawMessage, error) {
	reqBody := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	}

	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}

	if timeout <= 0 {
		timeout = defaultHTTPTimeout
	}
	client := newHTTPClient(timeout)
	resp, err := client.Post(serverURL, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}
	if len(respBody) > maxResponseBytes {
		return nil, fmt.Errorf("response is larger than the %d MB limit", maxResponseBytes/(1024*1024))
	}

	var rpcResp struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Data    struct {
				Name string `json:"name"`
			} `json:"data"`
		} `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	decodeErr := json.Unmarshal(respBody, &rpcResp)

	if decodeErr == nil && rpcResp.Error != nil {
		return nil, &RPCError{
			HTTPStatus: resp.StatusCode,
			Code:       rpcResp.Error.Code,
			Message:    rpcResp.Error.Message,
			ToolName:   rpcResp.Error.Data.Name,
		}
	}

	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{Status: resp.StatusCode, Body: truncate(strings.TrimSpace(string(respBody)), maxErrorBodyBytes)}
	}

	if decodeErr != nil {
		return nil, fmt.Errorf("decoding response: %w", decodeErr)
	}
	if len(rpcResp.Result) == 0 || string(rpcResp.Result) == "null" {
		return nil, errors.New("response missing both result and error")
	}
	return rpcResp.Result, nil
}

// CallToolResult calls an MCP tool and returns the full result.
func CallToolResult(serverURL, toolName string, arguments map[string]any, timeout time.Duration) (*ToolResult, error) {
	if arguments == nil {
		arguments = map[string]any{}
	}
	raw, err := Request(serverURL, "tools/call", map[string]any{
		"name":      toolName,
		"arguments": arguments,
	}, timeout)
	if err != nil {
		return nil, err
	}
	var result ToolResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("decoding tool result: %w", err)
	}
	result.Raw = raw
	return &result, nil
}

// CallTool calls an MCP tool with the default timeout and returns its text
// content and whether the tool reported an error.
func CallTool(serverURL, toolName string, arguments map[string]any) (string, bool, error) {
	result, err := CallToolResult(serverURL, toolName, arguments, defaultHTTPTimeout)
	if err != nil {
		return "", false, err
	}
	return result.Text(), result.IsError, nil
}

// truncate shortens s to at most n bytes without splitting a UTF-8 rune.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
