//go:build mac_classic

package runtime

import (
	"device/m68k"
	"runtime/volatile"
	"unsafe"
)

// Low memory globals of the ROM, see Inside Macintosh volume III, appendix D.
const macScrnBase = 0x824

// exceptionFrame is the stack after an exception stub pushed the vector number.
// See the M68000 Family Programmer's Reference Manual, appendix B.
type exceptionFrame struct {
	vector uint32
	words  [7]uint16
}

//go:extern tinygo_exceptions
var exceptions [0]byte

// setExceptionVector makes handleException handle a vector from 2 to 11.
func setExceptionVector(vector int) {
	const stubSize = 10 // see tinygo_exceptions
	stub := uintptr(unsafe.Pointer(&exceptions)) + uintptr(vector-2)*stubSize
	(*volatile.Register32)(unsafe.Pointer(uintptr(vector * 4))).Set(uint32(stub))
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
