// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package jsvm

import "fmt"

// Exception is a value JavaScript threw, where Go called it.
type Exception struct {
	val Value
	msg string
}

// Value returns what was thrown.
func (e *Exception) Value() Value { return e.val }

// Error describes what was thrown, with the stack of an Error.
func (e *Exception) Error() string { return e.msg }

// String is Error.
func (e *Exception) String() string { return e.msg }

// Unwrap returns the Go error the thrown value was made of by NewGoError,
// if it was.
func (e *Exception) Unwrap() error {
	if o, ok := e.val.(*Object); ok && o != nil {
		if err, ok := o.goValue.(error); ok {
			return err
		}
	}
	return nil
}

// InterruptedError is the error of a script that Interrupt stopped.
type InterruptedError struct{ v interface{} }

// Value returns what Interrupt was called with.
func (e *InterruptedError) Value() interface{} { return e.v }

func (e *InterruptedError) Error() string { return fmt.Sprint(e.v) }

// Unwrap returns the error Interrupt was called with, if it was one.
func (e *InterruptedError) Unwrap() error {
	err, _ := e.v.(error)
	return err
}

// CompilerSyntaxError is the error of source text that does not parse.
type CompilerSyntaxError struct{ err error }

func (e *CompilerSyntaxError) Error() string { return e.err.Error() }

// Unwrap returns the parser's error.
func (e *CompilerSyntaxError) Unwrap() error { return e.err }
