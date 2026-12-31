//go:build rp2040

package machine

import (
	"device/rp2"
	"unsafe"
)

// Atomic aliases, RP2040 datasheet section 2.1.2.
// https://datasheets.raspberrypi.com/rp2040/rp2040-datasheet.pdf
var (
	pwmSet   = (*rp2.PWM_Type)(unsafe.Add(unsafe.Pointer(rp2.PWM), 0x2000))
	pwmClear = (*rp2.PWM_Type)(unsafe.Add(unsafe.Pointer(rp2.PWM), 0x3000))
)

// SetIRQ enables or disables this PWM slice's wrap interrupt.
func (pwm *pwmGroup) SetIRQ(enabled bool) {
	mask := uint32(1) << pwm.peripheral()
	if enabled {
		pwmSet.IRQ_CTRL[0].INTE.Set(mask)
	} else {
		pwmClear.IRQ_CTRL[0].INTE.Set(mask)
	}
}

// ClearIRQ clears this PWM slice's pending wrap and forced interrupts.
func (pwm *pwmGroup) ClearIRQ() {
	mask := uint32(1) << pwm.peripheral()
	pwmClear.IRQ_CTRL[0].INTF.Set(mask)
	rp2.PWM.INTR.Set(mask)
}

// ForceIRQ forces an interrupt request for this PWM slice.
func (pwm *pwmGroup) ForceIRQ() {
	pwmSet.IRQ_CTRL[0].INTF.Set(uint32(1) << pwm.peripheral())
}

// IsIRQSet reports whether this slice has a pending enabled or forced interrupt.
func (pwm *pwmGroup) IsIRQSet() bool {
	return rp2.PWM.IRQ_CTRL[0].INTS.Get()&(uint32(1)<<pwm.peripheral()) != 0
}
