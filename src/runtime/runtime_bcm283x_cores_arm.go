//go:build (bcm2711 || bcm2836 || bcm2837) && scheduler.cores

package runtime

import (
	"device/arm"
	"device/bcm"
)

func currentCPU() uint32 {
	return uint32(arm.MPIDR()) % numCPU
}

// Implemented in targets/bcm283x_cores.S.
//
//export bcm283x_start_cores
func startCores(localBase uintptr)

func startSecondaryCores() {
	startCores(bcm.LocalBase)
}

func spinLoopWait() {
	arm.Yield()
}

// An event sent before wfe is not lost, because sev sets the event register.
func coreWait() {
	arm.WFE()
}

func schedulerEndWait(core uint32) {
	schedulerWakePending[core].Store(1)
	arm.DSB()
	arm.SEV()
}
