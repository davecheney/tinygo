//go:build bcm2711 && scheduler.cores

package runtime

import "device/arm64"

func currentCPU() uint32 {
	return uint32(arm64.MPIDR()) % numCPU
}

// Implemented in targets/bcm2711_arm64.S.
//
//export bcm2711_start_cores
func startSecondaryCores()

func spinLoopWait() {
	arm64.Yield()
}

// An event sent before wfe is not lost, because sev sets the event register.
func coreWait() {
	arm64.WFE()
}

func schedulerEndWait(core uint32) {
	schedulerWakePending[core].Store(1)
	arm64.DSB()
	arm64.SEV()
}
