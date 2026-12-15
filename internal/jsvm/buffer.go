// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import (
	"bytes"

	"github.com/hajimehoshi/ekuma"
)

// ArrayBuffer is an ArrayBuffer object.
type ArrayBuffer struct{ o *Object }

// pendingBuf is a copy of an ArrayBuffer's bytes that a host function
// holds, and the bytes as they were when it was made.
type pendingBuf struct {
	o          *Object
	data, snap []byte
}

// NewArrayBuffer returns an ArrayBuffer whose memory is data: Go and
// JavaScript see each other's writes. Its length does not change.
func (r *Runtime) NewArrayBuffer(data []byte) ArrayBuffer {
	o := r.gone()
	if r.enter() {
		defer r.leave()
		o = r.object(r.vm.NewArrayBuffer(data))
	}
	o.buf, o.goBuf = data, true
	return ArrayBuffer{o}
}

// Bytes returns the buffer's bytes.
//
// For a buffer that NewArrayBuffer made they are its memory. For one that
// JavaScript made they are a copy, since ekuma does not lend its memory.
// A host function that changes the copy has it written back to the buffer
// when the function returns; outside a host function the copy is Go's
// alone.
func (a ArrayBuffer) Bytes() []byte {
	if a.o == nil {
		return nil
	}
	if a.o.goBuf {
		return a.o.buf
	}
	r := a.o.r
	view, n, ok := r.byteView(a.o)
	if !ok {
		return nil
	}
	data := make([]byte, n)
	ekuma.CopyBytesToGo(data, view)
	if r.hostDepth > 0 {
		r.bufs = append(r.bufs, pendingBuf{a.o, data, bytes.Clone(data)})
	}
	return data
}

// byteView is a Uint8Array of a buffer's bytes, and their number. A
// detached buffer, or an object that is no buffer, has none.
func (r *Runtime) byteView(o *Object) (view ekuma.Value, n int, ok bool) {
	if !r.enter() {
		return view, 0, false
	}
	defer r.leave()
	view, err := r.h.bytes.Invoke(r.ctx, o.v)
	if r.check(err) != nil {
		return view, 0, false
	}
	length, err := view.Get(r.ctx, "length")
	if r.check(err) != nil {
		return view, 0, false
	}
	return view, length.Int(), true
}

// Detach detaches the buffer, so that it and its views have no bytes. It
// reports whether it did: a stopped runtime detaches nothing.
func (a ArrayBuffer) Detach() bool {
	if a.o == nil || !a.o.r.enter() {
		return false
	}
	defer a.o.r.leave()
	a.o.r.vm.DetachArrayBuffer(a.o.v)
	a.o.buf = nil
	return true
}

// flushBuffers writes back the copies that the host function now
// returning changed.
func (r *Runtime) flushBuffers(mark int) {
	for _, b := range r.bufs[mark:] {
		if bytes.Equal(b.data, b.snap) {
			continue
		}
		if view, _, ok := r.byteView(b.o); ok {
			ekuma.CopyBytesToJS(view, b.data)
		}
	}
	clear(r.bufs[mark:])
	r.bufs = r.bufs[:mark]
}
