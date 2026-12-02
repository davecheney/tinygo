//go:build sunxi_h3

package machine

import (
	"errors"
	"runtime/volatile"
	"unsafe"
)

// UART is a 16550 compatible UART of the H3. This driver polls the line status
// register and uses no interrupts.
type UART struct {
	Bus *uartRegs
}

type uartRegs struct {
	RBR_THR volatile.Register32 // 0x00: receive buffer, transmit holding
	IER     volatile.Register32 // 0x04
	IIR_FCR volatile.Register32 // 0x08
	LCR     volatile.Register32 // 0x0c
	MCR     volatile.Register32 // 0x10
	LSR     volatile.Register32 // 0x14
}

const (
	uartLSR_DR   = 1 << 0 // receive data ready
	uartLSR_THRE = 1 << 5 // transmit holding register empty
)

var (
	DefaultUART = UART0
	UART0       = &_UART0
	_UART0      = UART{Bus: (*uartRegs)(unsafe.Pointer(uintptr(0x01c28000)))}
)

// Configure accepts only the configuration of the U-Boot SPL, which sets UART0
// to 115200 baud, 8N1.
func (uart *UART) Configure(config UARTConfig) error {
	if !(config.BaudRate == 115200 || config.BaudRate == 0) {
		return errors.New("uart: only 115200 baud rate is supported")
	}
	return nil
}

// Write writes a slice of data bytes to the UART.
func (uart *UART) Write(data []byte) (n int, err error) {
	for _, c := range data {
		if err := uart.WriteByte(c); err != nil {
			return n, err
		}
	}
	return len(data), nil
}

// WriteByte waits until the transmit holding register is empty, then writes c.
func (uart *UART) WriteByte(c byte) error {
	for uart.Bus.LSR.Get()&uartLSR_THRE == 0 {
	}
	uart.Bus.RBR_THR.Set(uint32(c))
	return nil
}

// Buffered returns 1 if the receive buffer contains a byte, 0 otherwise.
func (uart *UART) Buffered() int {
	if uart.Bus.LSR.Get()&uartLSR_DR != 0 {
		return 1
	}
	return 0
}

// ReadByte waits until the receive buffer contains a byte, then returns it.
func (uart *UART) ReadByte() (byte, error) {
	for uart.Buffered() == 0 {
	}
	return byte(uart.Bus.RBR_THR.Get()), nil
}

// DTR is not connected on UART0.
func (uart *UART) DTR() bool {
	return false
}

// RTS is not connected on UART0.
func (uart *UART) RTS() bool {
	return false
}
