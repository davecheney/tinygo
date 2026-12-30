//go:build m68k && !qemu

package m68k

import "device"

// Status returns the status register.
func Status() uintptr {
	return device.AsmFull("moveq #0, {}\nmove.w %sr, {}", nil)
}

// DisableInterrupts masks all interrupts and returns the previous status
// register.
func DisableInterrupts() uintptr {
	// 0x46fc 0x2700 is move.w #0x2700, %sr. LLVM can not assemble it.
	return device.AsmFull("moveq #0, {}\nmove.w %sr, {}\n.short 0x46fc, 0x2700", nil)
}

// EnableInterrupts restores the status register that DisableInterrupts returned.
func EnableInterrupts(status uintptr) {
	device.AsmFull("move.w {status}, %sr", map[string]any{
		"status": status,
	})
}
