package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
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
