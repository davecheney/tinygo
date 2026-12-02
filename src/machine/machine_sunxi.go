//go:build sunxi

package machine

import (
	"runtime/volatile"
	"unsafe"
)

const deviceName = "Allwinner H3"

// Pin numbers: port A is 0-31, port B 32-63, ..., port G 192-223. Port L, in
// the R_PIO block, is 224-255.
const (
	PA0 Pin = 0*32 + iota
	PA1
	PA2
	PA3
	PA4
	PA5
	PA6
	PA7
	PA8
	PA9
	PA10
	PA11
	PA12
	PA13
	PA14
	PA15
	PA16
	PA17
	PA18
	PA19
	PA20
	PA21
)

const (
	PG0 Pin = 6*32 + iota
	PG1
	PG2
	PG3
	PG4
	PG5
	PG6
	PG7
	PG8
	PG9
	PG10
	PG11
	PG12
	PG13
)

const (
	PL0 Pin = 7*32 + iota
	PL1
	PL2
	PL3
	PL4
	PL5
	PL6
	PL7
	PL8
	PL9
	PL10
	PL11
)

const (
	PinInput PinMode = iota
	PinOutput
	PinInputPullup
	PinInputPulldown
)

const (
	pioBase  = 0x01c20800
	rpioBase = 0x01f02c00
	portSize = 0x24 // size of the register block of one port
)

// Pin function select values in the CFG registers.
const (
	pinFuncInput  = 0
	pinFuncOutput = 1
)

type pioPort struct {
	CFG  [4]volatile.Register32
	DAT  volatile.Register32
	DRV  [2]volatile.Register32
	PULL [2]volatile.Register32
}

func (p Pin) port() *pioPort {
	n := uintptr(p) / 32
	if n == 7 {
		return (*pioPort)(unsafe.Pointer(uintptr(rpioBase)))
	}
	return (*pioPort)(unsafe.Pointer(uintptr(pioBase + n*portSize)))
}

func (p Pin) bit() uint32 {
	return uint32(p) % 32
}

// Configure sets the function and pull resistor of the pin.
func (p Pin) Configure(config PinConfig) {
	port := p.port()
	bit := p.bit()

	fn := uint32(pinFuncInput)
	pull := uint32(0)
	switch config.Mode {
	case PinOutput:
		fn = pinFuncOutput
	case PinInputPullup:
		pull = 1
	case PinInputPulldown:
		pull = 2
	}

	cfg := &port.CFG[bit/8]
	shift := (bit % 8) * 4
	cfg.Set(cfg.Get()&^(0x7<<shift) | fn<<shift)

	pl := &port.PULL[bit/16]
	shift = (bit % 16) * 2
	pl.Set(pl.Get()&^(0x3<<shift) | pull<<shift)
}

// Set drives the pin high or low.
func (p Pin) Set(high bool) {
	dat := &p.port().DAT
	if high {
		dat.SetBits(1 << p.bit())
	} else {
		dat.ClearBits(1 << p.bit())
	}
}

// Get returns the current level of the pin.
func (p Pin) Get() bool {
	return p.port().DAT.HasBits(1 << p.bit())
}
