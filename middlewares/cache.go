package middlewares

import (
	"context"
	"crypto/sha256"
	"sync"
	"time"
)

// tokenCache keeps one answer per access token for ttl. Tokens are keyed by
// their SHA-256, so the cache never holds a usable token. Expired entries are
// dropped whenever a new one is stored.
type tokenCache[T any] struct {
	ttl     time.Duration
	mu      sync.Mutex
	entries map[[sha256.Size]byte]tokenCacheEntry[T]
}

type tokenCacheEntry[T any] struct {
	value T
	at    time.Time
}

func newTokenCache[T any](ttl time.Duration) *tokenCache[T] {
	return &tokenCache[T]{ttl: ttl, entries: map[[sha256.Size]byte]tokenCacheEntry[T]{}}
}

// get is the answer stored for token, if it is younger than ttl.
func (c *tokenCache[T]) get(token string) (T, bool) {
	key := sha256.Sum256([]byte(token))
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || time.Since(e.at) >= c.ttl {
		var zero T
		return zero, false
	}
	return e.value, true
}

// put stores token's answer and drops every expired entry.
func (c *tokenCache[T]) put(token string, value T) {
	key := sha256.Sum256([]byte(token))
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.entries {
		if time.Since(e.at) >= c.ttl {
			delete(c.entries, k)
		}
	}
	c.entries[key] = tokenCacheEntry[T]{value: value, at: time.Now()}
}

// CachedAuth wraps authenticate so that a token it accepted is trusted for ttl
// without asking again, saving a call to auth per request. Tokens are keyed by
// their SHA-256, and refusals and errors are never cached. Keep ttl short (a
// minute): a token auth revokes still works here until its entry expires.
func CachedAuth(authenticate AuthServiceFunc, ttl time.Duration) AuthServiceFunc {
	cache := newTokenCache[*User](ttl)
	return func(token string) (*User, error) {
		if user, ok := cache.get(token); ok {
			return user, nil
		}
		user, err := authenticate(token)
		if err != nil || user == nil {
			return user, err
		}
		cache.put(token, user)
		return user, nil
	}
}

// CachedTeam wraps team so that a caller's team is trusted for ttl without asking
// again. Answers are keyed by the SHA-256 of the caller's token (TokenFromContext),
// and errors are never cached. Keep ttl at a minute or less, as with CachedAuth.
func CachedTeam(team TeamFunc, ttl time.Duration) TeamFunc {
	cache := newTokenCache[[]string](ttl)
	return func(ctx context.Context) ([]string, error) {
		token := TokenFromContext(ctx)
		if uuids, ok := cache.get(token); ok {
			return uuids, nil
		}
		uuids, err := team(ctx)
		if err != nil {
			return nil, err
		}
		cache.put(token, uuids)
		return uuids, nil
	}
}
