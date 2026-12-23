// Package trace provides the step-by-step debug output enabled by --verbose.
// A nil Func is valid and discards everything, so components trace
// unconditionally and pay nothing when verbose mode is off.
package trace

import (
	"fmt"
	"io"
	"sync"
	"time"
)

// Func writes one trace line. Use Printf, which is safe on a nil Func.
type Func func(format string, args ...any)

// Printf writes one trace line, or nothing when f is nil.
func (f Func) Printf(format string, args ...any) {
	if f != nil {
		f(format, args...)
	}
}

// To returns a Func writing to w, one line per call, prefixed with the time
// elapsed since To was called, e.g. "[verbose +  3.2ms] config: loaded".
func To(w io.Writer) Func {
	start := time.Now()
	var mu sync.Mutex
	return func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		ms := float64(time.Since(start).Microseconds()) / 1000
		fmt.Fprintf(w, "[verbose +%7.1fms] "+format+"\n", append([]any{ms}, args...)...)
	}
}
