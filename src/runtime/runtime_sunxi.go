//go:build sunxi

package runtime

// This file implements the runtime for Allwinner SoCs that are loaded and
// started over FEL. See targets/sunxi-h3.S for the startup code.

import "unsafe"

// Address 16 is in SRAM A1, outside the program image.
const zeroSizeAllocPtr uintptr = 16

//go:extern _sbss
var _sbss [0]byte

//go:extern _ebss
var _ebss [0]byte

// Entry point for Go, called from _start.
//
//export main
func main() {
	preinit()
	initStdio()
	run()
	exit(0)
}

// preinit zeroes .bss. FEL writes the image directly into DRAM, so .data
// already has its initial values.
func preinit() {
	ptr := unsafe.Pointer(&_sbss)
	for ptr != unsafe.Pointer(&_ebss) {
		*(*uint32)(ptr) = 0
		ptr = unsafe.Add(ptr, 4)
	}
}

// The ARM generic timer counts at 24 MHz. _start writes this value to CNTFRQ.
const timerFrequency = 24_000_000

//export sunxi_read_cntpct
func readCNTPCT() uint64

func ticks() timeUnit {
	return timeUnit(readCNTPCT())
}

// One tick is 1e9/24e6 = 125/3 ns.
func ticksToNanoseconds(ticks timeUnit) int64 {
	return int64(ticks) * 125 / 3
}

func nanosecondsToTicks(ns int64) timeUnit {
	return timeUnit(ns * 3 / 125)
}

func sleepTicks(d timeUnit) {
	end := ticks() + d
	for ticks() < end {
	}
}

//export sunxi_return_to_fel
func returnToFEL(code int)

func exit(code int) {
	returnToFEL(code)
}

func abort() {
	returnToFEL(1)
}
