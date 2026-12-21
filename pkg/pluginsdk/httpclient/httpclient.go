// Package httpclient sends JSON requests for Silo plugins. It decodes
// responses up to 16 MiB and returns *StatusError for non-2xx responses.
// NewJSON leaves authentication to the plugin. New requires an API key.
package httpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultHTTPTimeout = 2 * time.Minute
	// maxResponseBody caps the JSON value the client decodes from a 2xx body.
	maxResponseBody = 16 << 20 // 16 MiB
	// maxOtherBody caps every other read: an error body, a body nobody
	// decodes, and the bytes left after the decoded value.
	maxOtherBody = 1 << 20 // 1 MiB
)

var errResponseTooLarge = fmt.Errorf("httpclient: response too large: over %d MiB", maxResponseBody>>20)

// defaultHTTPClient is shared so its connection pool survives across calls
// when callers supply no HTTP client.
var defaultHTTPClient = &http.Client{Timeout: defaultHTTPTimeout}

// Client talks to one API instance.
type Client struct {
	baseURL    string
	apiKey     *string // nil for NewJSON, including when a transport handles auth
	httpClient *http.Client
}

// StatusError is any non-2xx response. Message is the parsed {"message":...}
// field when present, else the trimmed raw body; Body is always the trimmed raw
// body. Pointer receiver so errors.As(err, &se) works.
type StatusError struct {
	StatusCode int
	Body       string
	Message    string
}

func (e *StatusError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = e.Body
	}
	if msg == "" {
		return fmt.Sprintf("httpclient: HTTP %d", e.StatusCode)
	}
	return fmt.Sprintf("httpclient: HTTP %d: %s", e.StatusCode, msg)
}

// New builds a client for services that require X-Api-Key. Requests fail
// before dispatch if the trimmed key is empty.
func New(baseURL, apiKey string, hc *http.Client) *Client {
	c := NewJSON(baseURL, hc)
	apiKey = strings.TrimSpace(apiKey)
	c.apiKey = &apiKey
	return c
}

// NewJSON builds a client without adding authentication headers. A plugin
// can supply its own http.Client with a transport that authenticates requests.
// A nil hc uses a shared client with a two minute timeout.
func NewJSON(baseURL string, hc *http.Client) *Client {
	if hc == nil {
		hc = defaultHTTPClient
	}
	return &Client{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		httpClient: hc,
	}
}

// GetJSON issues a GET and decodes into dest (dest may be nil).
func (c *Client) GetJSON(ctx context.Context, path string, dest any) error {
	return c.DoJSON(ctx, http.MethodGet, path, nil, dest)
}

// PostJSON issues a POST with a JSON body and decodes into dest.
func (c *Client) PostJSON(ctx context.Context, path string, body, dest any) error {
	return c.DoJSON(ctx, http.MethodPost, path, body, dest)
}

// DoJSON maps non-2xx responses to *StatusError. An empty successful
// response leaves dest untouched.
func (c *Client) DoJSON(ctx context.Context, method, path string, body, dest any) error {
	if c.baseURL == "" {
		return fmt.Errorf("httpclient: base url is required")
	}
	if c.apiKey != nil && *c.apiKey == "" {
		return fmt.Errorf("httpclient: api key is required")
	}

	var reader io.Reader
	if body != nil {
		var buf bytes.Buffer
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return fmt.Errorf("httpclient: encode request: %w", err)
		}
		reader = &buf
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("httpclient: create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if c.apiKey != nil {
		req.Header.Set("X-Api-Key", *c.apiKey)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("httpclient: request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxOtherBody))
		trimmed := strings.TrimSpace(string(raw))
		return &StatusError{StatusCode: resp.StatusCode, Body: trimmed, Message: parseMessage(raw)}
	}
	if dest == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxOtherBody))
		return nil
	}
	limited := &io.LimitedReader{R: resp.Body, N: maxResponseBody}
	err = json.NewDecoder(limited).Decode(dest)
	// Drain trailing bytes (bounded) so the connection can be pooled/reused on
	// every path, including when decode fails on a malformed body.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxOtherBody))
	if errors.Is(err, io.ErrUnexpectedEOF) && limited.N == 0 {
		// The value was cut off at the cap, not malformed.
		return errResponseTooLarge
	}
	if err != nil && err != io.EOF {
		return fmt.Errorf("httpclient: decode response: %w", err)
	}
	return nil
}

// parseMessage extracts the "message" field from an error body, falling back to
// the trimmed raw body.
func parseMessage(raw []byte) string {
	var envelope struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &envelope) == nil && envelope.Message != "" {
		return envelope.Message
	}
	return strings.TrimSpace(string(raw))
}
