//go:build bcm2835

package runtime

import (
	"runtime/volatile"
	"unsafe"
)

// The mini UART. U-Boot configures it for 115200 8N1, so this code does not
// change its configuration. BCM2835 ARM Peripherals, section 2.2.2.
const (
	auxMUBase   = 0x20215000
	auxLSRDR    = 1 << 0 // data ready
	auxLSRTXEmp = 1 << 5 // transmitter can accept at least one byte
)

var (
	auxMUIO  = (*volatile.Register32)(unsafe.Pointer(uintptr(auxMUBase + 0x40)))
	auxMULSR = (*volatile.Register32)(unsafe.Pointer(uintptr(auxMUBase + 0x54)))
)

func initStdio() {}

func putchar(c byte) {
	if c == '\n' {
		miniUARTWrite('\r')
	}
	miniUARTWrite(c)
}

func miniUARTWrite(c byte) {
	for auxMULSR.Get()&auxLSRTXEmp == 0 {
	}
	auxMUIO.Set(uint32(c))
}

func getchar() byte {
	for buffered() == 0 {
	}
	return byte(auxMUIO.Get())
}

func buffered() int {
	if auxMULSR.Get()&auxLSRDR != 0 {
		return 1
	}
	return 0
}
