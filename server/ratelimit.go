package main

import (
	"sync"
	"time"
)

type limitBucket struct {
	count int
	reset time.Time
}

// Limiter is a small in-memory fixed-window limiter. The service is documented
// as single-instance, so process memory is the right scope for these counters.
type Limiter struct {
	mu      sync.Mutex
	buckets map[string]*limitBucket
}

func NewLimiter() *Limiter {
	return &Limiter{buckets: make(map[string]*limitBucket)}
}

// Allow reports whether the key may perform one more action. When denied it
// also returns how long the caller should wait before retrying.
func (l *Limiter) Allow(key string, limit int, window time.Duration, now time.Time) (bool, time.Duration) {
	if limit <= 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buckets) > 4096 {
		for k, b := range l.buckets {
			if now.After(b.reset) {
				delete(l.buckets, k)
			}
		}
	}
	b, ok := l.buckets[key]
	if !ok || !now.Before(b.reset) {
		l.buckets[key] = &limitBucket{count: 1, reset: now.Add(window)}
		return true, 0
	}
	if b.count >= limit {
		return false, b.reset.Sub(now)
	}
	b.count++
	return true, 0
}

// Reset clears all counters (used by tests).
func (l *Limiter) Reset() {
	l.mu.Lock()
	l.buckets = make(map[string]*limitBucket)
	l.mu.Unlock()
}
