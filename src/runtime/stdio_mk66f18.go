//go:build nxp && mk66f18

package runtime

import "machine"

func putchar(c byte) {
	machine.PutcharUART(machine.UART0, c)
}

func getchar() byte {
	uart := stdioUART()
	for uart.Buffered() == 0 {
		Gosched()
	}
	v, _ := uart.ReadByte()
	return v
}

func buffered() int {
	return stdioUART().Buffered()
}

// stdioUART configures UART0 on first use, as PutcharUART does, so that its
// interrupt fills the receive buffer.
func stdioUART() *machine.UART {
	if !machine.UART0.Configured {
		machine.UART0.Configure(machine.UARTConfig{})
	}
	return machine.UART0
}

func initStdio() {
}
