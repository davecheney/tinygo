//go:build mac_classic

package runtime

import (
	"device/m68k"
	"runtime/volatile"
	"unsafe"
)

// Low memory globals of the ROM, see Inside Macintosh volume III, appendix D.
const macScrnBase = 0x824

// 6522 versatile interface adapter, see Inside Macintosh volume III, chapter 2
// "The Macintosh Hardware".
const (
	viaBase = 0xefe1fe
	viaT1CL = viaBase + 4<<9
	viaT1CH = viaBase + 5<<9
	viaT1LL = viaBase + 6<<9
	viaT1LH = viaBase + 7<<9
	viaACR  = viaBase + 11<<9
	viaIFR  = viaBase + 13<<9
	viaIER  = viaBase + 14<<9

	viaIntT1 = 0x40
	viaSet   = 0x80
)

func reg8(addr uintptr) *volatile.Register8 {
	return (*volatile.Register8)(unsafe.Pointer(addr))
}

//go:extern tinygo_interrupt1
var interrupt1 [0]byte

//go:extern tinygo_interruptIgnore
var interruptIgnore [0]byte

//go:extern tinygo_exceptions
var exceptions [0]byte

//export main
func main() {
	// The memory from the screen upward belongs to the hardware.
	heapEnd = *(*uintptr)(unsafe.Pointer(uintptr(macScrnBase)))

	initInterrupts()
	// This resets the serial chip. The ROM uses its interrupts for the mouse.
	initStdio()
	initTimer()
	run()
	exit(0)
}

// initInterrupts replaces the exception vectors of the ROM.
func initInterrupts() {
	reg8(viaIER).Set(0x7f) // disable all
	reg8(viaIFR).Set(0x7f) // clear all

	vectors := (*[48]volatile.Register32)(unsafe.Pointer(uintptr(0)))
	for i := 12; i < len(vectors); i++ {
		vectors[i].Set(uint32(uintptr(unsafe.Pointer(&interruptIgnore))))
	}
	for i := 2; i < 12; i++ {
		const stubSize = 10 // see tinygo_exceptions
		stub := uintptr(unsafe.Pointer(&exceptions)) + uintptr(i-2)*stubSize
		vectors[i].Set(uint32(stub))
	}
	vectors[25].Set(uint32(uintptr(unsafe.Pointer(&interrupt1))))
}

// initTimer starts timer 1 as a free-running 16-bit down counter. The period is
// two more than the latch, see the MOS 6522 datasheet, "Timer 1 Free-Run Mode".
func initTimer() {
	reg8(viaACR).Set(reg8(viaACR).Get()&0x3f | 0x40)
	reg8(viaT1LL).Set(0xfe)
	reg8(viaT1CH).Set(0xff)
	timerLast, _ = timerCount()
	reg8(viaIER).Set(viaSet | viaIntT1)
	m68k.EnableInterrupts(0x2000)
}

var (
	timerLast  uint16
	timerTotal timeUnit
)

// timerCount returns the number of clock cycles in the current timer period, and
// whether a new period started since the previous call.
func timerCount() (count uint16, wrapped bool) {
	high := reg8(viaT1CH).Get()
	for {
		if reg8(viaIFR).Get()&viaIntT1 != 0 {
			wrapped = true
		}
		low := reg8(viaT1CL).Get() // also clears the interrupt flag
		next := reg8(viaT1CH).Get()
		if next == high {
			return ^(uint16(high)<<8 | uint16(low)), wrapped
		}
		if next > high {
			// The read of the low byte can clear the flag of this new period.
			wrapped = true
		}
		high = next
	}
}

func ticks() timeUnit {
	mask := m68k.DisableInterrupts()
	now, wrapped := timerCount()
	timerTotal += timeUnit(now) - timeUnit(timerLast)
	if wrapped {
		timerTotal += 1 << 16
	}
	timerLast = now
	t := timerTotal
	m68k.EnableInterrupts(mask)
	return t
}

// handleVIA runs at the start of each timer period, to count the periods.
//
//export tinygo_handleVIA
func handleVIA() {
	ticks()
}

// The VIA clock is 783360 Hz, which is 306/390625 cycles for each nanosecond.
func ticksToNanoseconds(ticks timeUnit) int64 {
	return int64(ticks) * 390625 / 306
}

func nanosecondsToTicks(ns int64) timeUnit {
	return timeUnit(ns * 306 / 390625)
}

func sleepTicks(d timeUnit) {
	end := ticks() + d
	for ticks() < end {
	}
}

// exceptionFrame is the stack after an exception stub pushed the vector number.
// See the M68000 Family Programmer's Reference Manual, appendix B.
type exceptionFrame struct {
	vector uint32
	words  [7]uint16
}

//export tinygo_handleException
func handleException(frame *exceptionFrame) {
	words := frame.words[:]
	printstring("fatal error: exception vector ")
	printuint32(frame.vector)
	if frame.vector <= 3 {
		// Bus error and address error.
		printstring(" address ")
		printptr(uintptr(words[1])<<16 | uintptr(words[2]))
		words = words[4:]
	}
	printstring(" at pc ")
	printptr(uintptr(words[1])<<16 | uintptr(words[2]))
	printnl()
	abort()
}

func exit(code int) {
	abort()
}

func abort() {
	m68k.DisableInterrupts()
	for {
	}
}
