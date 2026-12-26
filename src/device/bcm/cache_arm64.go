//go:build bcm2711

package bcm

import "device/arm64"

func cleanDCache(addr, size uintptr)      { arm64.CleanDCache(addr, size) }
func invalidateDCache(addr, size uintptr) { arm64.InvalidateDCache(addr, size) }
