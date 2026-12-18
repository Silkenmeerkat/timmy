package blankname

import "io"

// Embedded interfaces have no method name and must not crash the scanner.
type rc interface {
	io.Reader
	Close() error
}

func call(f func()) { f() } // plain function calls have no selector
