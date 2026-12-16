package middleware

import (
	"sync"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/handler/http/response"
	"github.com/gofiber/fiber/v2"
)

type rateLimitEntry struct {
	count     int
	resetTime time.Time
}

type MemoryRateLimiter struct {
	mu      sync.Mutex
	entries map[string]*rateLimitEntry
	maxReq  int
	window  time.Duration
}

func NewMemoryRateLimiter(maxReq int, window time.Duration) *MemoryRateLimiter {
	return &MemoryRateLimiter{
		entries: make(map[string]*rateLimitEntry),
		maxReq:  maxReq,
		window:  window,
	}
}

func (l *MemoryRateLimiter) Middleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		key := c.IP()
		now := time.Now()

		l.mu.Lock()
		defer l.mu.Unlock()

		entry, exists := l.entries[key]
		if !exists || now.After(entry.resetTime) {
			l.entries[key] = &rateLimitEntry{
				count:     1,
				resetTime: now.Add(l.window),
			}
			return c.Next()
		}

		if entry.count >= l.maxReq {
			return response.JSONError(c, fiber.StatusTooManyRequests, "RATE_LIMITED", "too many requests, please slow down")
		}

		entry.count++
		return c.Next()
	}
}
