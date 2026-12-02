//go:build sunxi

package runtime

import (
	"runtime/volatile"
	"unsafe"
)

// UART0, a 16550 compatible UART. The U-Boot SPL configures it for 115200 8N1.
const (
	uart0Base   = 0x01c28000
	uartLSRDR   = 1 << 0 // receive data ready
	uartLSRTHRE = 1 << 5 // transmit holding register empty
)

var (
	uart0RBR = (*volatile.Register32)(unsafe.Pointer(uintptr(uart0Base + 0x00)))
	uart0THR = (*volatile.Register32)(unsafe.Pointer(uintptr(uart0Base + 0x00)))
	uart0LSR = (*volatile.Register32)(unsafe.Pointer(uintptr(uart0Base + 0x14)))
)

func initStdio() {}

func putchar(c byte) {
	if c == '\n' {
		uart0Write('\r')
	}
	uart0Write(c)
}

func uart0Write(c byte) {
	for uart0LSR.Get()&uartLSRTHRE == 0 {
	}
	uart0THR.Set(uint32(c))
}

func getchar() byte {
	for buffered() == 0 {
	}
	return byte(uart0RBR.Get())
}

func buffered() int {
	if uart0LSR.Get()&uartLSRDR != 0 {
		return 1
	}
	return 0
}
