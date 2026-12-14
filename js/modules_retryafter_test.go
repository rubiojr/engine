// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-webengine/engine/dom"
)

// A module answered 429 with Retry-After: 1 must be fetched again only after
// that second has passed. The fixed 150ms/300ms backoff retried inside the
// window, drew another 429, ran out of attempts and dropped the module.
func TestFetchModuleHonoursRetryAfter(t *testing.T) {
	var mu sync.Mutex
	var first time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if first.IsZero() {
			first = time.Now()
		}
		if time.Since(first) < time.Second {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("export const x = 1;"))
	}))
	defer srv.Close()
	root, err := dom.Parse(`<html><body></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	sess := Begin(root, Options{PageURL: srv.URL + "/", Client: srv.Client(), Timeout: 10 * time.Second})
	defer sess.Close()
	start := time.Now()
	src, err := sess.b.fetchModule(context.Background(), srv.URL+"/chunk.js")
	elapsed := time.Since(start)
	if err != nil || src != "export const x = 1;" {
		t.Fatalf("module not fetched: err=%v src=%q", err, src)
	}
	if elapsed < 900*time.Millisecond {
		t.Errorf("retried after %v, want to wait for Retry-After (about 1s)", elapsed)
	}
}
