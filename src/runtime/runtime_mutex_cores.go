//go:build scheduler.cores

package runtime

import "internal/runtime/atomic"

type runtimeSpinLock struct {
	state atomic.Uint32
}

func (lock *runtimeSpinLock) Lock() {
	for !lock.state.CompareAndSwap(0, 1) {
	}
}

func (lock *runtimeSpinLock) Unlock() {
	lock.state.Store(0)
}

type timerLock = runtimeSpinLock
type randLock = runtimeSpinLock
type synctestLock = runtimeSpinLock
type channelLock = runtimeSpinLock
