//go:build mac_toolbox

package runtime

import (
	"runtime/volatile"
	"unsafe"
)

// This file keeps the traps and the interrupts of the ROM, for programs that
// call the Toolbox.

// Low memory globals, see Inside Macintosh volume III, appendix D.
const (
	macBufPtr   = 0x10c
	macStkLowPt = 0x110
	macTicks    = 0x16a
)

func lowMem(addr uintptr) *volatile.Register32 {
	return (*volatile.Register32)(unsafe.Pointer(addr))
}

//export main
func main() {
	// The memory from BufPtr or the screen upward belongs to the ROM.
	heapEnd = uintptr(lowMem(macScrnBase).Get())
	if end := uintptr(lowMem(macBufPtr).Get()); end > heapStart && end < heapEnd {
		heapEnd = end
	}

	// Zero stops the stack sniffer, which reports a goroutine stack as an error.
	// See Inside Macintosh volume II, chapter 1.
	lowMem(macStkLowPt).Set(0)

	// Keep vector 10, the entry of the Toolbox.
	for i := 2; i < 12; i++ {
		if i != 10 {
			setExceptionVector(i)
		}
	}

	initStdio()
	run()
	exit(0)
}

func ticks() timeUnit {
	return timeUnit(lowMem(macTicks).Get())
}

// A tick is one frame of the screen, 370 lines of 352 cycles at 7.8336 MHz.
const macNanosecondsPerTick = 16625817

func ticksToNanoseconds(ticks timeUnit) int64 {
	return int64(ticks) * macNanosecondsPerTick
}

func nanosecondsToTicks(ns int64) timeUnit {
	return timeUnit((ns + macNanosecondsPerTick - 1) / macNanosecondsPerTick)
}

func sleepTicks(d timeUnit) {
	end := ticks() + d
	for ticks() < end {
	}
}
