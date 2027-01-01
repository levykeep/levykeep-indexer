package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/levykeep/levykeep-indexer/internal/decode"
	"github.com/levykeep/levykeep-indexer/internal/store"
)

type fakeReader struct {
	err    error
	before string
	limit  int
}

func (f *fakeReader) Ping(context.Context) error { return f.err }
func (f *fakeReader) EstateEvents(_ context.Context, _ int64, before string, limit int) ([]decode.Event, error) {
	f.before, f.limit = before, limit
	return nil, f.err
}
func (f *fakeReader) WorkEvents(context.Context, int64) ([]decode.Event, error) {
	return []decode.Event{{ID: "1", Name: "work_proposed"}}, f.err
}
func (f *fakeReader) Summary(_ context.Context, id int64) (store.Summary, error) {
	return store.Summary{EstateID: id, ToReserve: "75"}, f.err
}

func get(t *testing.T, reader *fakeReader, path string) (int, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	Handler(reader, log).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder.Code, recorder.Body.String()
}

func TestRoutes(t *testing.T) {
	for _, test := range []struct {
		path string
		code int
		body string
	}{
		{"/healthz", 200, `"ok"`},
		{"/v1/estates/1/events", 200, `{"events":[]}`},
		{"/v1/estates/7/summary", 200, `"estateId":7`},
		{"/v1/works/1/events", 200, `work_proposed`},
		{"/v1/estates/0/events", 400, `positive integer`},
		{"/v1/estates/abc/summary", 400, `positive integer`},
		{"/v1/estates/1/events?limit=201", 400, `between 1 and 200`},
		{"/nope", 404, ``},
	} {
		code, body := get(t, &fakeReader{}, test.path)
		if code != test.code || !strings.Contains(body, test.body) {
			t.Errorf("%s: got %d %s", test.path, code, body)
		}
	}
}

func TestPagingIsPassedToTheStore(t *testing.T) {
	reader := &fakeReader{}
	get(t, reader, "/v1/estates/1/events?before=abc&limit=10")
	if reader.before != "abc" || reader.limit != 10 {
		t.Errorf("got before=%q limit=%d", reader.before, reader.limit)
	}
}

func TestErrorsDoNotLeakDetails(t *testing.T) {
	code, body := get(t, &fakeReader{err: errors.New("password=secret")}, "/v1/estates/1/summary")
	if code != 500 || strings.Contains(body, "secret") {
		t.Errorf("got %d %s", code, body)
	}
}
