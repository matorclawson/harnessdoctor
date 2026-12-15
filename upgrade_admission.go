package main

import (
	"crypto/hmac"
	"net/http"
	"time"
)

// upgradeAdmission is a prototype only: it is not registered on the server.
// A future worker must independently verify the target and serialize jobs.
func (a *access) upgradeAdmission(cache *releaseCache, installed string, rollbackSafe func() bool, submit func(string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := a.session(r, "owner")
		if !a.enabled || token == "" {
			http.Error(w, "owner sign-in required", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost || r.URL.RawQuery != "" {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		if err := r.ParseForm(); err != nil || len(r.PostForm) != 3 || len(r.PostForm["csrf"]) != 1 || len(r.PostForm["tag"]) != 1 || len(r.PostForm["confirm"]) != 1 || !hmac.Equal([]byte(a.mac(token)), []byte(r.PostForm.Get("csrf"))) || r.PostForm.Get("confirm") != "upgrade" {
			http.Error(w, "invalid confirmation", http.StatusBadRequest)
			return
		}
		tag := r.PostForm.Get("tag")
		latest, ok := cache.peek(time.Now())
		order, err := compareStableRelease(tag, installed)
		if !ok || !latest.Available || tag != latest.Tag || err != nil || order <= 0 {
			http.Error(w, "release is unavailable or changed", http.StatusConflict)
			return
		}
		// Until rollback preservation is established, no request can reach the
		// worker. The worker must independently revalidate this under its fence.
		if rollbackSafe == nil || !rollbackSafe() {
			http.Error(w, "safe rollback unavailable", http.StatusServiceUnavailable)
			return
		}
		if submit == nil || submit(tag) != nil {
			http.Error(w, "upgrade worker unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}
}
