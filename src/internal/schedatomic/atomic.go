//go:build !tinygo.unicore

package schedatomic

// Atomics implementation for non-cooperative systems (multithreaded, etc).
// These atomic types use real atomic instructions.

import "internal/runtime/atomic"

type (
	Int32  = atomic.Int32
	Uint32 = atomic.Uint32
)
