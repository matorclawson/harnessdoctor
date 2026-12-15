package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"sync"
	"time"
)

const latestReleaseURL = "https://api.github.com/repos/rodriveracom/harnessdoctor/releases/latest"

// discoverLatestRelease fetches advisory release metadata only. The returned
// tag is not authorization to install; the privileged verifier must establish
// the artifact's identity and compare it against the installed version again.
func discoverLatestRelease(ctx context.Context) (string, error) {
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	defer transport.CloseIdleConnections()
	return queryLatestRelease(ctx, transport)
}

// The transport parameter permits isolated tests without accepting a URL from
// a caller. Production uses its own TLS transport and no environment proxy.
func queryLatestRelease(ctx context.Context, transport http.RoundTripper) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "harnessdoctor-release-check")
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("release check unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", errors.New("release check unavailable")
	}
	return parseLatestRelease(res.Body)
}

// releaseCheck is advisory. A failed refresh retains the last successful tag
// with its original timestamp and marks the latest attempt unavailable.
type releaseCheck struct {
	Tag                    string
	SucceededAt, CheckedAt time.Time
	Available              bool
}

type releaseCache struct {
	mu        sync.Mutex
	fetchMu   sync.Mutex
	result    releaseCheck
	attempted bool
}

// check serializes refreshes and rate-limits failures as well as successes.
// A backward clock invalidates the cache instead of extending freshness.
func (c *releaseCache) check(ctx context.Context, now time.Time, fetch func(context.Context) (string, error)) releaseCheck {
	c.fetchMu.Lock()
	defer c.fetchMu.Unlock()
	c.mu.Lock()
	if c.attempted && !now.Before(c.result.CheckedAt) && now.Sub(c.result.CheckedAt) < 5*time.Minute {
		result := c.result
		c.mu.Unlock()
		return result
	}
	c.mu.Unlock()
	tag, err := fetch(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.attempted = true
	c.result.CheckedAt = now
	c.result.Available = err == nil && stableReleaseTag(tag)
	if c.result.Available {
		c.result.Tag, c.result.SucceededAt = tag, now
	}
	return c.result
}

// releaseCheckHandler only exposes advisory metadata when owner authentication
// is configured. The outer access middleware authenticates each request.
func releaseCheckHandler(ownerSignIn bool, cache *releaseCache, fetch func(context.Context) (string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !ownerSignIn {
			http.Error(w, "owner sign-in required", http.StatusForbidden)
			return
		}
		result := cache.check(r.Context(), time.Now(), fetch)
		jsonOut(w, result)
	}
}

// peek never waits for the network; an expired result is not reported current.
func (c *releaseCache) peek(now time.Time) (releaseCheck, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	result := c.result
	if !c.attempted {
		return result, false
	}
	if now.Before(result.CheckedAt) || now.Sub(result.CheckedAt) >= 5*time.Minute {
		result.Available = false
	}
	return result, true
}
