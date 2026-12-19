//go:build lpc18xx

package runtime

import (
	"device/arm"
	"device/nxp"
	"machine"
	_ "machine/usb/cdc"
	"runtime/volatile"
)

var tickCounter volatile.Register64

//export Reset_Handler
func main() {
	preinit()

	// The Tessel bootloader jumps here with interrupts disabled.
	arm.Asm("cpsie i")

	configureClock()
	arm.SetupSystemTimer(machine.CPUFrequency() / 1000)

	run()
	exit(0)
}

func init() {
	// InitSerial allocates for the USB stack, so it runs after the heap is initialized.
	initStdio()
}

// configureClock runs the core from PLL1 at 180 MHz, set up by the Tessel bootloader.
// Above 110 MHz the core must first run at a middle frequency for 50 us, see UM10430 CGU chapter, PLL1 description.
func configureClock() {
	nxp.CGU.BASE_M3_CLK.Set(nxp.CGU_BASE_M3_CLK_CLK_SEL_IDIVA<<nxp.CGU_BASE_M3_CLK_CLK_SEL_Pos | nxp.CGU_BASE_M3_CLK_AUTOBLOCK)
	for i := 0; i < 4500; i++ {
		arm.Asm("nop")
	}
	nxp.CGU.BASE_M3_CLK.Set(nxp.CGU_BASE_M3_CLK_CLK_SEL_PLL1<<nxp.CGU_BASE_M3_CLK_CLK_SEL_Pos | nxp.CGU_BASE_M3_CLK_AUTOBLOCK)
}

func ticksToNanoseconds(value timeUnit) int64 {
	return int64(value * 1000_000)
}

func nanosecondsToTicks(ns int64) timeUnit {
	return timeUnit(ns / 1000_000)
}

//go:linkname ticks runtime.ticks
func ticks() timeUnit {
	return timeUnit(tickCounter.Get())
}

func sleepTicks(d timeUnit) {
	if d <= 0 {
		return
	}
	stop := ticks() + d
	for ticks() < stop {
		waitForEvents()
	}
}

func waitForEvents() {
	arm.Asm("wfe")
}

//export SysTick_Handler
func handleSysTick() {
	tickCounter.Set(tickCounter.Get() + 1)
}
