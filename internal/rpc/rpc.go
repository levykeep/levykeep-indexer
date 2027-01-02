// Package rpc is a small client for the two Stellar RPC methods the indexer needs.
package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Event is one contract event as returned by getEvents.
type Event struct {
	ID         string    `json:"id"`
	Ledger     uint32    `json:"ledger"`
	ClosedAt   time.Time `json:"ledgerClosedAt"`
	ContractID string    `json:"contractId"`
	TxHash     string    `json:"txHash"`
	Topic      []string  `json:"topic"`
	Value      string    `json:"value"`
}

// Page is one page of events.
type Page struct {
	Events       []Event `json:"events"`
	Cursor       string  `json:"cursor"`
	LatestLedger uint32  `json:"latestLedger"`
	OldestLedger uint32  `json:"oldestLedger"`
}

// CursorLedger reads the ledger number from the top 32 bits of a cursor.
func CursorLedger(cursor string) (uint32, error) {
	head, _, _ := strings.Cut(cursor, "-")
	position, err := strconv.ParseUint(head, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse cursor %q: %w", cursor, err)
	}
	return uint32(position >> 32), nil
}

// Error is an error reported by the RPC server.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message) }

// Client calls a Stellar RPC server.
type Client struct {
	url  string
	http *http.Client
}

// New returns a client for the server at url.
func New(url string) *Client {
	return &Client{url: url, http: &http.Client{Timeout: 30 * time.Second}}
}

// Events returns events from the given contracts. It resumes from cursor when
// one is set and starts at startLedger otherwise.
func (c *Client) Events(ctx context.Context, contracts []string, cursor string, startLedger uint32, limit int) (Page, error) {
	pagination := map[string]any{"limit": limit}
	params := map[string]any{
		"filters":    []any{map[string]any{"type": "contract", "contractIds": contracts}},
		"pagination": pagination,
	}
	if cursor != "" {
		pagination["cursor"] = cursor
	} else {
		params["startLedger"] = startLedger
	}
	var page Page
	err := c.call(ctx, "getEvents", params, &page)
	return page, err
}

// OldestLedger returns the oldest ledger the server still holds.
func (c *Client) OldestLedger(ctx context.Context) (uint32, error) {
	var health struct {
		OldestLedger uint32 `json:"oldestLedger"`
	}
	err := c.call(ctx, "getHealth", nil, &health)
	return health.OldestLedger, err
}

func (c *Client) call(ctx context.Context, method string, params, out any) error {
	request := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		request["params"] = params
	}
	body, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode %s: %w", method, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build %s request: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", method, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("call %s: unexpected status %s", method, resp.Status)
	}
	var reply struct {
		Result json.RawMessage `json:"result"`
		Error  *Error          `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		return fmt.Errorf("decode %s reply: %w", method, err)
	}
	if reply.Error != nil {
		return fmt.Errorf("%s: %w", method, reply.Error)
	}
	if err := json.Unmarshal(reply.Result, out); err != nil {
		return fmt.Errorf("decode %s result: %w", method, err)
	}
	return nil
}
