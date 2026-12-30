//go:build mac_toolbox

package machine

// The ROM owns the serial chip, because its interrupts move the mouse. The
// console only writes to the screen.

func configurePort(config UARTConfig) {
}

func writePort(b byte) {
}

func (c *Console) Buffered() int {
	return 0
}

func (c *Console) ReadByte() (byte, error) {
	return 0, errNoByte
}
