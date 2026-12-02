//go:build nanopi_neo_air

package machine

// LEDs on the FriendlyARM NanoPi NEO Air, both active high.
const (
	LED            = LED_STATUS
	LED_STATUS Pin = PA10 // blue
	LED_PWR    Pin = PL10 // green
)
