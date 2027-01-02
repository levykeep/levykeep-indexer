package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// serve answers every call with the given status and body, and keeps the last
// request it was sent.
func serve(t *testing.T, status int, body string) (*Client, *map[string]any) {
	t.Helper()
	sent := &map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*sent = map[string]any{}
		if err := json.NewDecoder(r.Body).Decode(sent); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return New(server.URL), sent
}

func TestEventsStartsAtALedgerOrACursor(t *testing.T) {
	client, sent := serve(t, 200, `{"result":{"events":[{"id":"7","ledger":5}],"cursor":"next","latestLedger":9}}`)
	page, err := client.Events(context.Background(), []string{"C1"}, "", 42, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 1 || page.Events[0].ID != "7" || page.Cursor != "next" || page.LatestLedger != 9 {
		t.Errorf("page %+v", page)
	}
	params := (*sent)["params"].(map[string]any)
	if (*sent)["method"] != "getEvents" || params["startLedger"] != 42.0 {
		t.Errorf("sent %v", *sent)
	}

	if _, err := client.Events(context.Background(), []string{"C1"}, "saved", 42, 10); err != nil {
		t.Fatal(err)
	}
	// RPC servers refuse a request that has both.
	params = (*sent)["params"].(map[string]any)
	if _, both := params["startLedger"]; both || params["pagination"].(map[string]any)["cursor"] != "saved" {
		t.Errorf("sent %v", *sent)
	}
}

func TestOldestLedger(t *testing.T) {
	client, sent := serve(t, 200, `{"result":{"oldestLedger":123}}`)
	oldest, err := client.OldestLedger(context.Background())
	if err != nil || oldest != 123 || (*sent)["method"] != "getHealth" {
		t.Errorf("oldest = %d, err = %v, sent %v", oldest, err, *sent)
	}
}

func TestRPCErrorKeepsItsCode(t *testing.T) {
	client, _ := serve(t, 200, `{"error":{"code":-32600,"message":"bad range"}}`)
	_, err := client.OldestLedger(context.Background())
	var rpcErr *Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != -32600 || rpcErr.Message != "bad range" {
		t.Errorf("err = %v", err)
	}
}

func TestBadRepliesAreErrors(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"status", 503, `{"result":{"oldestLedger":1}}`, "unexpected status 503"},
		{"invalid JSON", 200, `<html>`, "decode getHealth reply"},
		{"wrong result type", 200, `{"result":[]}`, "decode getHealth result"},
	} {
		client, _ := serve(t, test.status, test.body)
		if _, err := client.OldestLedger(context.Background()); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: err = %v, want %q", test.name, err, test.want)
		}
	}
}
