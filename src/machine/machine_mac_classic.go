//go:build mac_classic

package machine

import (
	"runtime/volatile"
	"unsafe"
)

const deviceName = "mac-classic"

func (p Pin) Set(high bool) {
	// no pins defined
}

const (
	// Low memory global with the address of the screen.
	macScrnBase = 0x824

	macScreenWidth  = 512
	macScreenHeight = 342
	macScreenStride = macScreenWidth / 8

	consoleLineHeight = 9
	consoleColumns    = macScreenStride
	consoleLines      = macScreenHeight / consoleLineHeight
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

// Console writes text to the screen and to the modem port, and reads from the
// modem port.
type Console struct {
	column int
	line   int
}

var (
	DefaultUART = &console
	console     Console
)

// Configure clears the screen and configures the modem port. The default is
// 9600 baud, 8 data bits, no parity, 1 stop bit.
func (c *Console) Configure(config UARTConfig) error {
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

	screen := macScreen()
	for i := range screen {
		screen[i] = 0
	}
	c.column = 0
	c.line = 0
	return nil
}

func sccDelay() {
	reg8(viaORB).Get()
}

func macScreen() *[macScreenHeight * macScreenStride]byte {
	return *(**[macScreenHeight * macScreenStride]byte)(unsafe.Pointer(uintptr(macScrnBase)))
}

func (c *Console) WriteByte(b byte) error {
	c.draw(b)

	// A byte takes about 100 loops. Do not wait forever if there is no port.
	for range 500 {
		sccDelay()
		if reg8(sccReadCtl).Get()&sccTxEmpty != 0 {
			break
		}
	}
	sccDelay()
	reg8(sccWriteData).Set(b)
	return nil
}

func (c *Console) Write(data []byte) (n int, err error) {
	for _, b := range data {
		c.WriteByte(b)
	}
	return len(data), nil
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

// draw writes one character to the screen.
func (c *Console) draw(b byte) {
	switch b {
	case '\r':
		c.column = 0
		return
	case '\n':
		c.column = 0
		c.newline()
		return
	case '\t':
		c.column = (c.column + 8) &^ 7
		return
	case '\b':
		c.column = max(c.column-1, 0)
		return
	}
	if c.column >= consoleColumns {
		c.column = 0
		c.newline()
	}
	glyph := &font5x7['?'-' ']
	if b >= ' ' && int(b-' ') < len(font5x7) {
		glyph = &font5x7[b-' ']
	}
	screen := macScreen()
	offset := c.line*consoleLineHeight*macScreenStride + c.column
	for y := range 8 {
		// The font has one byte for each column, with the top pixel in bit 0.
		row := byte(0)
		for x, bits := range glyph {
			row |= bits >> y & 1 << (6 - x)
		}
		screen[offset] = row
		offset += macScreenStride
	}
	c.column++
}

// newline moves to the next line and scrolls the screen at the last line.
func (c *Console) newline() {
	if c.line < consoleLines-1 {
		c.line++
		return
	}
	const (
		lineSize = consoleLineHeight * macScreenStride
		size     = consoleLines * lineSize
	)
	screen := macScreen()
	copy(screen[:size-lineSize], screen[lineSize:size])
	clear(screen[size-lineSize : size])
}
