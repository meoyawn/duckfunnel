package server

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	limitIdle = 10 * time.Minute

	// A public client's secret is in people's hands, so its callers are held back one by one and together.
	publicPerSecond      = 2
	publicBurst          = 60
	publicTotalPerSecond = 200
	publicTotalBurst     = 1000

	// Guessing a secret or a link must stay slow.
	guessPerSecond = 1
	guessBurst     = 30
)

type bucket struct {
	limiter *rate.Limiter
	used    time.Time
}

// limits holds one token bucket per key.
type limits struct {
	mu      sync.Mutex
	buckets map[string]*bucket
}

func newLimits() *limits { return &limits{buckets: map[string]*bucket{}} }

func (l *limits) allow(key string, perSecond rate.Limit, burst int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	found, ok := l.buckets[key]
	if !ok {
		found = &bucket{limiter: rate.NewLimiter(perSecond, burst)}
		l.buckets[key] = found
	}
	found.used = time.Now()
	return found.limiter.Allow()
}

func (l *limits) sweep() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, each := range l.buckets {
		if time.Since(each.used) > limitIdle {
			delete(l.buckets, key)
		}
	}
}
