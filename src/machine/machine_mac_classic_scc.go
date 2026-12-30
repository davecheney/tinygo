//go:build mac_classic && !mac_toolbox

package machine

import (
	"runtime/volatile"
	"unsafe"
)

// Channel A of the Zilog 8530, the modem port. See Inside Macintosh volume III,
// chapter 2 "The Macintosh Hardware".
const (
	sccReadCtl   = 0x9ffff8 + 2
	sccReadData  = 0x9ffff8 + 6
	sccWriteCtl  = 0xbffff9 + 2
	sccWriteData = 0xbffff9 + 6

	sccRxAvailable = 1 << 0
	sccTxEmpty     = 1 << 2

	// Reading the VIA takes one cycle of its 783 kHz clock, enough time for the
	// recovery of the SCC between two accesses.
	viaORB = 0xefe1fe
)

func reg8(addr uintptr) *volatile.Register8 {
	return (*volatile.Register8)(unsafe.Pointer(addr))
}

func configurePort(config UARTConfig) {
	if config.BaudRate == 0 {
		config.BaudRate = 9600
	}
	// The clock is 3.672 MHz, see the Zilog SCC user manual, "Baud Rate
	// Generator".
	const clock = 3672000 / (2 * 16)
	divisor := (clock+config.BaudRate/2)/config.BaudRate - 2
	reg8(sccReadCtl).Get() // the next write selects a register
	for _, reg := range [...][2]byte{
		{9, 0xc0},  // reset, all interrupts disabled
		{4, 0x44},  // 16x clock, 1 stop bit, no parity
		{3, 0xc0},  // receive 8 bits
		{5, 0xe2},  // transmit 8 bits, DTR, RTS
		{11, 0x50}, // clocks from the baud rate generator
		{12, byte(divisor)},
		{13, byte(divisor >> 8)},
		{14, 0x01}, // enable the baud rate generator
		{3, 0xc1},  // enable the receiver
		{5, 0xea},  // enable the transmitter
	} {
		sccDelay()
		reg8(sccWriteCtl).Set(reg[0])
		sccDelay()
		reg8(sccWriteCtl).Set(reg[1])
	}
}

func sccDelay() {
	reg8(viaORB).Get()
}

func writePort(b byte) {
	// A byte takes about 100 loops. Do not wait forever if there is no port.
	for range 500 {
		sccDelay()
		if reg8(sccReadCtl).Get()&sccTxEmpty != 0 {
			break
		}
	}
	sccDelay()
	reg8(sccWriteData).Set(b)
}

func (c *Console) Buffered() int {
	sccDelay()
	if reg8(sccReadCtl).Get()&sccRxAvailable != 0 {
		return 1
	}
	return 0
}

func (c *Console) ReadByte() (byte, error) {
	if c.Buffered() == 0 {
		return 0, errNoByte
	}
	sccDelay()
	return reg8(sccReadData).Get(), nil
}
