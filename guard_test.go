// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

//go:build !webengine_nojs

package engine

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestHeapGuardedContextDisabled covers the negative-cap disable path.
func TestHeapGuardedContextDisabled(t *testing.T) {
	e := New()
	e.MaxJSHeapBytes = -1
	ctx, stop := e.heapGuardedContext(context.Background())
	if ctx.Err() != nil {
		t.Error("a disabled guard must not pre-cancel the context")
	}
	stop()
	if ctx.Err() == nil {
		t.Error("stop must cancel the derived context")
	}
}

// TestHeapGuardedContextStop covers the normal stop path (no heap trip).
func TestHeapGuardedContextStop(t *testing.T) {
	e := New()
	ctx, stop := e.heapGuardedContext(context.Background())
	if ctx.Err() != nil {
		t.Fatal("guard cancelled before any heap growth")
	}
	stop()
	if ctx.Err() == nil {
		t.Error("stop must cancel the derived context")
	}
}

// TestHeapGuardedContextTripsOnGrowth covers the watchdog firing: an allocation
// that grows the heap past the cap cancels the context. A GC before the guard is
// created settles the baseline to the live set (HeapAlloc is a GC sawtooth, so a
// transient baseline could otherwise sit above a small post-GC live+alloc), and
// the allocation is an order of magnitude over the cap so it trips regardless of
// GC timing.
//
// Also covers that the trip is LOGGED (engine#342 follow-up): the guard
// cancels a context it derives itself, never the caller's own — so a caller
// watching only its own ctx.Err() sees nothing, and before this fix neither
// did anyone else. go-wasmcontainers lost three rounds of investigation to
// exactly that silence (the render "completed" with no error, its own
// context stayed nil, and the real cause — this guard tripping on the
// Interpreter engine's heavier memory footprint — was invisible from either
// side) before it was traced back here by reading the source directly.
func TestHeapGuardedContextTripsOnGrowth(t *testing.T) {
	e := New()
	e.MaxJSHeapBytes = 8 << 20 // 8MB cap
	var logs []string
	e.JSLog = func(s string) { logs = append(logs, s) }
	runtime.GC() // settle the baseline the guard is about to capture
	ctx, stop := e.heapGuardedContext(context.Background())
	defer stop()
	// Allocate ~96MB and keep it live so HeapAlloc stays well above base+8MB.
	blob := make([]byte, 96<<20)
	for i := 0; i < len(blob); i += 4096 {
		blob[i] = byte(i)
	}
	select {
	case <-ctx.Done():
		// cancelled as expected
	case <-time.After(4 * time.Second):
		t.Error("heap guard did not cancel after heap growth")
	}
	runtime.KeepAlive(blob)

	var found bool
	for _, l := range logs {
		if strings.Contains(l, "heap guard") && strings.Contains(l, "render cancelled") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("heap guard tripped silently: want a JSLog line naming the heap guard, got %v", logs)
	}
}
