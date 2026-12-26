//go:build baremetal

package arm64

import "C"

// DisableInterrupts disables all interrupts, and returns the old interrupt
// state.
//
//export tinygo_arm64_disable_interrupts
func DisableInterrupts() uintptr

// EnableInterrupts restores the interrupt state from DisableInterrupts.
//
//export tinygo_arm64_enable_interrupts
func EnableInterrupts(mask uintptr)

// DSB is a data synchronization barrier.
//
//export tinygo_arm64_dsb
func DSB()

// SEV sends an event to all processors.
//
//export tinygo_arm64_sev
func SEV()

// WFE waits for an event.
//
//export tinygo_arm64_wfe
func WFE()

// Yield tells the processor that this core is in a spin loop.
//
//export tinygo_arm64_yield
func Yield()

// MPIDR returns the multiprocessor affinity register, which identifies the core.
//
//export tinygo_arm64_get_mpidr
func MPIDR() uintptr

// CleanDCache writes the data cache lines that hold [addr, addr+size) to memory.
//
//export tinygo_arm64_clean_dcache
func CleanDCache(addr, size uintptr)

// InvalidateDCache drops the data cache lines that hold [addr, addr+size).
// Dirty data in those lines is lost.
//
//export tinygo_arm64_invalidate_dcache
func InvalidateDCache(addr, size uintptr)
