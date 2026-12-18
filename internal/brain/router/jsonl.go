package router

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// maxLineBytes bounds one JSONL record; records here are tiny, so a line
// anywhere near this size is corrupt.
const maxLineBytes = 1 << 20

// decodeLines calls fn with each non-blank line decoded strictly into a T
// (unknown fields and trailing garbage are errors). Errors name the line.
func decodeLines[T any](r io.Reader, fn func(T) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, maxLineBytes)
	for n := 1; sc.Scan(); n++ {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var v T
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&v); err != nil {
			return fmt.Errorf("line %d: %w", n, err)
		}
		if dec.More() {
			return fmt.Errorf("line %d: unexpected data after JSON value", n)
		}
		if err := fn(v); err != nil {
			return fmt.Errorf("line %d: %w", n, err)
		}
	}
	return sc.Err()
}

func readFile[T any](path string, load func(io.Reader) (T, error)) (T, error) {
	f, err := os.Open(path)
	if err != nil {
		var zero T
		return zero, err
	}
	defer func() { _ = f.Close() }() // read-only handle: nothing to lose on close
	return load(f)
}
