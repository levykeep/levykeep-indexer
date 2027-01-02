package api

import (
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Limiter gives every client address a bucket of requests that refills
// steadily.
type Limiter struct {
	perMinute float64
	header    string
	now       func() time.Time

	mu      sync.Mutex
	buckets map[netip.Prefix]bucket
	swept   time.Time
}

type bucket struct {
	left float64
	at   time.Time
}

// NewLimiter allows perMinute requests a minute from each address. Set header
// only behind a proxy that overwrites it, because clients can send any header.
// With an empty header the address of the connection is used.
func NewLimiter(perMinute int, header string) *Limiter {
	return &Limiter{perMinute: float64(perMinute), header: header, now: time.Now, buckets: map[netip.Prefix]bucket{}}
}

// Wrap answers 429 for clients over the limit. Health checks are not counted.
func (l *Limiter) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			if wait := l.take(l.client(r)); wait > 0 {
				w.Header().Set("Access-Control-Allow-Origin", "*")
				w.Header().Set("Access-Control-Expose-Headers", "Retry-After")
				w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
				fail(w, http.StatusTooManyRequests, "too many requests")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// take uses up one request, or returns how long to wait for the next one.
func (l *Limiter) take(client netip.Prefix) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	// A bucket is full again after a minute, so forgetting it changes nothing.
	if now.Sub(l.swept) >= time.Minute {
		for key, b := range l.buckets {
			if now.Sub(b.at) >= time.Minute {
				delete(l.buckets, key)
			}
		}
		l.swept = now
	}
	left := l.perMinute
	if b, ok := l.buckets[client]; ok {
		left = min(left, b.left+now.Sub(b.at).Minutes()*l.perMinute)
	}
	if left < 1 {
		return time.Duration((1 - left) / l.perMinute * float64(time.Minute))
	}
	l.buckets[client] = bucket{left: left - 1, at: now}
	return 0
}

func (l *Limiter) client(r *http.Request) netip.Prefix {
	if l.header != "" {
		if addr, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get(l.header))); err == nil {
			return network(addr)
		}
	}
	// A connection without a readable address shares one bucket with the others.
	addr, _ := netip.ParseAddrPort(r.RemoteAddr)
	return network(addr.Addr())
}

// network groups IPv6 addresses by /64, since one client usually has that many.
func network(addr netip.Addr) netip.Prefix {
	addr = addr.Unmap().WithZone("")
	bits := addr.BitLen()
	if addr.Is6() {
		bits = 64
	}
	prefix, _ := addr.Prefix(bits)
	return prefix
}
