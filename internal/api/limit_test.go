package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type caller struct {
	t       *testing.T
	limiter *Limiter
	now     time.Time
}

func limited(t *testing.T, perMinute int, header string) *caller {
	c := &caller{t: t, limiter: NewLimiter(perMinute, header), now: time.Unix(1_000_000, 0)}
	c.limiter.now = func() time.Time { return c.now }
	return c
}

func (c *caller) call(path, remote string, headers ...string) *httptest.ResponseRecorder {
	c.t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.RemoteAddr = remote
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	c.limiter.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(w, r)
	return w
}

func (c *caller) want(code int, path, remote string, headers ...string) {
	c.t.Helper()
	if got := c.call(path, remote, headers...).Code; got != code {
		c.t.Errorf("%s from %s %v: got %d, want %d", path, remote, headers, got, code)
	}
}

func TestLimitRefillsOverTime(t *testing.T) {
	c := limited(t, 2, "")
	c.want(200, "/", "192.0.2.1:1")
	c.want(200, "/", "192.0.2.1:2")
	refused := c.call("/", "192.0.2.1:3")
	if refused.Code != 429 || refused.Header().Get("Retry-After") != "30" || refused.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("got %d %v", refused.Code, refused.Header())
	}
	c.want(200, "/healthz", "192.0.2.1:4")
	c.want(200, "/", "192.0.2.2:1")
	c.now = c.now.Add(30 * time.Second)
	c.want(200, "/", "192.0.2.1:5")
	c.want(429, "/", "192.0.2.1:6")
}

func TestForwardedAddressNeedsConfiguration(t *testing.T) {
	c := limited(t, 1, "")
	c.want(200, "/", "192.0.2.1:1", "X-Forwarded-For", "198.51.100.1", "CF-Connecting-IP", "198.51.100.1")
	c.want(429, "/", "192.0.2.1:1", "X-Forwarded-For", "198.51.100.2", "CF-Connecting-IP", "198.51.100.2")

	c = limited(t, 1, "CF-Connecting-IP")
	c.want(200, "/", "192.0.2.1:1", "CF-Connecting-IP", "198.51.100.1")
	c.want(200, "/", "192.0.2.1:1", "CF-Connecting-IP", "198.51.100.2")
	c.want(429, "/", "192.0.2.1:1", "CF-Connecting-IP", "198.51.100.1")
	// Anything unreadable falls back to the connection's own address.
	c.want(200, "/", "192.0.2.1:1", "CF-Connecting-IP", "nonsense")
	c.want(429, "/", "192.0.2.1:1")
}

func TestIPv6ClientsShareTheirNetwork(t *testing.T) {
	c := limited(t, 1, "")
	c.want(200, "/", "[2001:db8::1]:1")
	c.want(429, "/", "[2001:db8::2]:1")
	c.want(200, "/", "[2001:db8:0:1::1]:1")
	c.want(200, "/", "[::ffff:192.0.2.1]:1")
	c.want(429, "/", "192.0.2.1:1")
}

func TestIdleClientsAreForgotten(t *testing.T) {
	c := limited(t, 5, "")
	c.want(200, "/", "192.0.2.1:1")
	c.now = c.now.Add(2 * time.Minute)
	c.want(200, "/", "192.0.2.2:1")
	if n := len(c.limiter.buckets); n != 1 {
		t.Errorf("%d buckets left, want 1", n)
	}
}
