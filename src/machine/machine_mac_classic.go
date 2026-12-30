//go:build mac_classic

package machine

import "unsafe"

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
	configurePort(config)

	screen := macScreen()
	for i := range screen {
		screen[i] = 0
	}
	c.column = 0
	c.line = 0
	return nil
}

func macScreen() *[macScreenHeight * macScreenStride]byte {
	return *(**[macScreenHeight * macScreenStride]byte)(unsafe.Pointer(uintptr(macScrnBase)))
}

func (c *Console) WriteByte(b byte) error {
	c.draw(b)
	writePort(b)
	return nil
}

func (c *Console) Write(data []byte) (n int, err error) {
	for _, b := range data {
		c.WriteByte(b)
	}
	return len(data), nil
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
