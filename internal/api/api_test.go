package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/levykeep/levykeep-indexer/internal/decode"
	"github.com/levykeep/levykeep-indexer/internal/store"
)

type fakeReader struct {
	err      error
	progress *store.Progress
	ledger   []decode.Event
	names    []string
	before   string
	limit    int
}

func (f *fakeReader) Progress(context.Context) (*store.Progress, error) { return f.progress, f.err }
func (f *fakeReader) EstateEvents(_ context.Context, _ int64, names []string, before string, limit int) ([]decode.Event, error) {
	f.names, f.before, f.limit = names, before, limit
	return nil, f.err
}
func (f *fakeReader) WorkEvents(context.Context, int64) ([]decode.Event, error) {
	return []decode.Event{{ID: "1", Name: "work_proposed"}}, f.err
}
func (f *fakeReader) Summary(_ context.Context, id int64) (store.Summary, error) {
	return store.Summary{EstateID: id, Totals: store.Totals{ToReserve: "75"}}, f.err
}
func (f *fakeReader) Months(_ context.Context, id int64) ([]store.Month, error) {
	if id == 2 {
		return nil, f.err
	}
	return []store.Month{{Month: "2027-01", Totals: store.Totals{OperatingSpent: "40"}}}, f.err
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
		{"/v1/estates/1/months", 200, `{"months":[{"month":"2027-01","payments":0`},
		{"/v1/estates/2/months", 200, `{"months":[]}`},
		{"/v1/works/1/events", 200, `work_proposed`},
		{"/v1/estates/0/events", 400, `positive integer`},
		{"/v1/estates/abc/summary", 400, `positive integer`},
		{"/v1/estates/1/events?limit=201", 400, `between 1 and 200`},
		{"/v1/estates/1/events?name=levy_paid&name=nope", 400, `unknown event name`},
		{"/v1/estates/1/events?name=", 400, `unknown event name`},
		{"/nope", 404, ``},
	} {
		code, body := get(t, &fakeReader{}, test.path)
		if code != test.code || !strings.Contains(body, test.body) {
			t.Errorf("%s: got %d %s", test.path, code, body)
		}
	}
}

func TestHealthReportsLag(t *testing.T) {
	code, body := get(t, &fakeReader{progress: &store.Progress{LastLedger: 900, CursorAgeSeconds: 7200}}, "/healthz")
	if code != 200 || strings.TrimSpace(body) != `{"status":"ok","lastLedger":900,"cursorAgeSeconds":7200}` {
		t.Errorf("got %d %s", code, body)
	}
	code, body = get(t, &fakeReader{}, "/healthz")
	if code != 200 || strings.TrimSpace(body) != `{"status":"ok"}` {
		t.Errorf("before the first save: got %d %s", code, body)
	}
	if code, _ = get(t, &fakeReader{err: errors.New("down")}, "/healthz"); code != 503 {
		t.Errorf("without a database: got %d", code)
	}
}

func TestPagingIsPassedToTheStore(t *testing.T) {
	reader := &fakeReader{}
	get(t, reader, "/v1/estates/1/events?before=abc&limit=10")
	if reader.before != "abc" || reader.limit != 10 {
		t.Errorf("got before=%q limit=%d", reader.before, reader.limit)
	}
}

func TestNamesArePassedToTheStore(t *testing.T) {
	reader := &fakeReader{}
	get(t, reader, "/v1/estates/1/events?name=levy_paid&name=vote_opened")
	if !slices.Equal(reader.names, []string{"levy_paid", "vote_opened"}) {
		t.Errorf("got %v", reader.names)
	}
}

func TestErrorsDoNotLeakDetails(t *testing.T) {
	code, body := get(t, &fakeReader{err: errors.New("password=secret")}, "/v1/estates/1/summary")
	if code != 500 || strings.Contains(body, "secret") {
		t.Errorf("got %d %s", code, body)
	}
}
