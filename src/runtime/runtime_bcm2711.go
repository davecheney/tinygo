//go:build bcm2711

package runtime

import "device/bcm"

// The firmware lowers the ARM clock to 600 MHz one minute after a reset, unless
// a program sets the clock. See initial_turbo in the config.txt documentation.
func init() {
	const armClock = 3
	rate := [8]uint32{8 * 4, 0, 0x00030004, 8, 0, armClock, 0, 0} // get maximum
	if bcm.Mailbox0.Property(rate[:]) != nil {
		return
	}
	set := [9]uint32{9 * 4, 0, 0x00038002, 12, 0, armClock, rate[6], 0, 0} // set
	bcm.Mailbox0.Property(set[:])
}
