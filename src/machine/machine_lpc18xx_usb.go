//go:build lpc18xx

package machine

// USB device driver for USB0 on the LPC18xx. The controller is the same
// family as the i.MX RT1062 USB controller, see the USB0 chapter in UM10430.

import (
	"device/arm"
	"device/nxp"
	"machine/usb"
	"runtime/interrupt"
	"runtime/volatile"
	"unsafe"
)

const NumberOfUSBEndpoints = 6

// DMA memory for the queue heads, transfer descriptors and packet buffers.
// The queue head list must be 2 KiB aligned, so the base is aligned at run time.
var usbRAM [0x800 + usbRAMSize]byte

const usbRAMSize = 0x900

func usbRAMBase() uintptr    { return (uintptr(unsafe.Pointer(&usbRAM)) + 0x7FF) &^ 0x7FF }
func usbDQHBase() uintptr    { return usbRAMBase() + 0x000 } // 12 * 64 B
func usbDTDBase() uintptr    { return usbRAMBase() + 0x300 } // 12 * 32 B
func usbOutBufBase() uintptr { return usbRAMBase() + 0x480 } // 6 * 64 B
func usbInBufBase() uintptr  { return usbRAMBase() + 0x600 } // 6 * 64 B
func usbEP0InBase() uintptr  { return usbRAMBase() + 0x780 } // 384 B for EP0 IN control data

const usbEP0InLen = 384

// Endpoint queue head (dQH), 64 bytes.
type usbDQH struct {
	config  volatile.Register32
	current volatile.Register32
	next    volatile.Register32
	token   volatile.Register32
	pages   [5]volatile.Register32
	_       uint32
	setup   [2]volatile.Register32
	_       [4]uint32
}

// Endpoint transfer descriptor (dTD), 32 bytes.
type usbDTD struct {
	next  volatile.Register32
	token volatile.Register32
	pages [5]volatile.Register32
	_     uint32
}

const (
	dtdTerminate   = 0x1
	dtdTokenActive = 0x80
	dtdTokenIOC    = 0x8000
	dqhIOS         = 0x8000     // interrupt on setup
	dqhZLTDisable  = 0x20000000 // disable automatic zero-length packet
)

func dqh(ep uint32, in bool) *usbDQH {
	i := 2 * ep
	if in {
		i++
	}
	return (*usbDQH)(unsafe.Pointer(usbDQHBase() + uintptr(i)*64))
}

func dtd(ep uint32, in bool) *usbDTD {
	i := 2 * ep
	if in {
		i++
	}
	return (*usbDTD)(unsafe.Pointer(usbDTDBase() + uintptr(i)*32))
}

func epOutBuf(ep uint32) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(usbOutBufBase()+uintptr(ep)*64)), 64)
}

func epInBuf(ep uint32) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(usbInBufBase()+uintptr(ep)*64)), 64)
}

func ep0InXferBuf() []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(usbEP0InBase())), usbEP0InLen)
}

// endptCtrl returns ENDPTCTRL[ep] (the registers are consecutive).
func endptCtrl(ep uint32) *volatile.Register32 {
	return (*volatile.Register32)(unsafe.Add(unsafe.Pointer(&nxp.USB0.ENDPTCTRL0), 4*uintptr(ep)))
}

// ENDPTCTRL bits (same layout for every endpoint).
const (
	epctrlRXS    = 0x1     // RX stall
	epctrlRXR    = 0x40    // RX data toggle reset
	epctrlRXE    = 0x80    // RX enable
	epctrlTXS    = 0x10000 // TX stall
	epctrlTXR    = 0x400000
	epctrlTXE    = 0x800000
	epctrlRXTPos = 2
	epctrlTXTPos = 18
)

// Bound for hardware wait loops, far longer than any real operation takes.
const usbSpinLimit = 5_000_000

// Configure the USB peripheral. The config is here for compatibility with the UART interface.
func (dev *USBDevice) Configure(config UARTConfig) {
	if dev.initcomplete {
		return
	}

	if usb.Serial == "" {
		usb.Serial = lpc18xxSerialNumber()
	}

	usbClockInit()

	// Reset the controller (the bootloader used it).
	nxp.USB0.USBCMD_D.SetBits(nxp.USB0_USBCMD_D_RST)
	for nxp.USB0.USBCMD_D.HasBits(nxp.USB0_USBCMD_D_RST) {
	}

	// Device mode, setup lockout disabled (we use the setup tripwire instead).
	nxp.USB0.USBMODE_D.Set(nxp.USB0_USBMODE_D_CM1_0_DEVICE_CONTROLLER<<nxp.USB0_USBMODE_D_CM1_0_Pos | nxp.USB0_USBMODE_D_SLOM)

	usbRAMClear()
	dqh(0, false).config.Set(64<<16 | dqhIOS)
	dqh(0, true).config.Set(64 << 16)
	nxp.USB0.ENDPOINTLISTADDR.Set(uint32(usbDQHBase()))

	// The shared machine/usb stack assumes 64-byte (full-speed) endpoints.
	nxp.USB0.PORTSC1_D.SetBits(nxp.USB0_PORTSC1_D_PFSC)

	nxp.USB0.USBINTR_D.Set(nxp.USB0_USBSTS_D_UI | nxp.USB0_USBSTS_D_URI)

	intr := interrupt.New(nxp.IRQ_USB0, handleUSBIRQ)
	intr.Enable()

	dev.initcomplete = true
	dev.Attach()
}

// usbClockInit runs USB0 from PLL0USB at 480 MHz, fed by the 12 MHz crystal.
// The PLL values are from CGU_SetPLL0 in lpc18xx_cgu.c of the NXP LPC18xx driver library.
func usbClockInit() {
	if nxp.CGU.XTAL_OSC_CTRL.HasBits(nxp.CGU_XTAL_OSC_CTRL_ENABLE) {
		nxp.CGU.XTAL_OSC_CTRL.ClearBits(nxp.CGU_XTAL_OSC_CTRL_HF | nxp.CGU_XTAL_OSC_CTRL_BYPASS)
		nxp.CGU.XTAL_OSC_CTRL.ClearBits(nxp.CGU_XTAL_OSC_CTRL_ENABLE)
		// The crystal needs about 250 us to start, see UM10430 CGU XTAL_OSC_CTRL.
		for i := 0; i < 12_000; i++ {
			arm.Asm("nop")
		}
	}

	nxp.CGU.PLL0USB_CTRL.SetBits(nxp.CGU_PLL0USB_CTRL_PD)
	nxp.CGU.PLL0USB_MDIV.Set(0xB<<17 | 0x10<<22 | 0x7FFA)
	nxp.CGU.PLL0USB_NP_DIV.Set(98 | 514<<12)
	nxp.CGU.PLL0USB_CTRL.Set(nxp.CGU_PLL0USB_CTRL_CLK_SEL_CRYSTAL_OSCILLATOR<<nxp.CGU_PLL0USB_CTRL_CLK_SEL_Pos |
		nxp.CGU_PLL0USB_CTRL_DIRECTI | nxp.CGU_PLL0USB_CTRL_DIRECTO | nxp.CGU_PLL0USB_CTRL_CLKEN | nxp.CGU_PLL0USB_CTRL_AUTOBLOCK)
	for i := 0; !nxp.CGU.PLL0USB_STAT.HasBits(nxp.CGU_PLL0USB_STAT_LOCK); i++ {
		if i > usbSpinLimit {
			break
		}
	}

	nxp.CGU.BASE_USB0_CLK.Set(nxp.CGU_BASE_USB0_CLK_CLK_SEL_PLL0USB<<nxp.CGU_BASE_USB0_CLK_CLK_SEL_Pos | nxp.CGU_BASE_USB0_CLK_AUTOBLOCK)
	nxp.CCU1.CLK_M3_USB0_CFG.SetBits(nxp.CCU1_CLK_M3_USB0_CFG_RUN)
	nxp.CREG.CREG0.ClearBits(nxp.CREG_CREG0_USB0PHY)
}

// lpc18xxSerialNumber returns 24 hex digits from the unique ID in OTP bank 0.
func lpc18xxSerialNumber() string {
	const hex = "0123456789abcdef"
	var b [24]byte
	for w := 0; w < 3; w++ {
		v := (*volatile.Register32)(unsafe.Pointer(uintptr(0x40045000 + 4*w))).Get()
		for i := 0; i < 8; i++ {
			b[w*8+7-i] = hex[v&0xF]
			v >>= 4
		}
	}
	return string(b[:])
}

func usbRAMClear() {
	p := unsafe.Slice((*volatile.Register32)(unsafe.Pointer(usbRAMBase())), usbRAMSize/4)
	for i := range p {
		p[i].Set(0)
	}
}

// Attach connects the device to the USB bus (run the controller).
func (dev *USBDevice) Attach() {
	nxp.USB0.USBCMD_D.SetBits(nxp.USB0_USBCMD_D_RS)
}

// Detach disconnects the device from the USB bus.
func (dev *USBDevice) Detach() {
	nxp.USB0.USBCMD_D.ClearBits(nxp.USB0_USBCMD_D_RS)
}

func handleUSBIRQ(intr interrupt.Interrupt) {
	status := nxp.USB0.USBSTS_D.Get()
	nxp.USB0.USBSTS_D.Set(status)

	if status&nxp.USB0_USBSTS_D_URI != 0 {
		handleUSBBusReset()
	}

	if status&nxp.USB0_USBSTS_D_UI != 0 {
		// SETUP packets land in the dQH's setup area, flagged in ENDPTSETUPSTAT.
		for {
			ss := nxp.USB0.ENDPTSETUPSTAT.Get()
			if ss == 0 {
				break
			}
			nxp.USB0.ENDPTSETUPSTAT.Set(ss)
			if ss&1 != 0 {
				handleEP0Setup()
			}
		}

		comp := nxp.USB0.ENDPTCOMPLETE.Get()
		if comp != 0 {
			nxp.USB0.ENDPTCOMPLETE.Set(comp)

			for ep := uint32(1); ep < NumberOfUSBEndpoints; ep++ {
				if comp&(1<<ep) != 0 {
					n := 64 - int((dtd(ep, false).token.Get()>>16)&0x7FFF)
					buf := epOutBuf(ep)[:n]
					if usbRxHandler[ep] == nil || usbRxHandler[ep](buf) {
						AckUsbOutTransfer(ep)
					}
				}
			}

			for ep := uint32(1); ep < NumberOfUSBEndpoints; ep++ {
				if comp&(1<<(16+ep)) != 0 {
					if usbTxHandler[ep] != nil {
						usbTxHandler[ep]()
					}
				}
			}
		}
	}
}

// IN endpoints whose in-flight transfer was cancelled by a bus reset flush.
// Only touched from the USB interrupt handler.
var usbTxCancelled uint32

// usbSetupIn is true while the current EP0 setup is a control read
// (device to host). Its status stage is an OUT packet.
var usbSetupIn bool

func handleUSBBusReset() {
	// See the bus reset section of the USB0 chapter in UM10430.
	nxp.USB0.ENDPTSETUPSTAT.Set(nxp.USB0.ENDPTSETUPSTAT.Get())
	nxp.USB0.ENDPTCOMPLETE.Set(nxp.USB0.ENDPTCOMPLETE.Get())
	for i := 0; nxp.USB0.ENDPTPRIME.Get() != 0; i++ {
		if i > usbSpinLimit {
			break
		}
	}
	for ep := uint32(1); ep < NumberOfUSBEndpoints; ep++ {
		if dtd(ep, true).token.Get()&dtdTokenActive != 0 {
			usbTxCancelled |= 1 << ep
		}
	}
	nxp.USB0.ENDPTFLUSH.Set(0xFFFFFFFF)
	nxp.USB0.DEVICEADDR.Set(0)
	usbConfiguration = 0
}

// handleEP0Setup reads the setup packet (guarded by the setup tripwire) and
// dispatches it to the shared stack.
func handleEP0Setup() {
	var raw [8]byte
	for i := 0; ; i++ {
		if i > usbSpinLimit {
			return
		}
		nxp.USB0.USBCMD_D.SetBits(nxp.USB0_USBCMD_D_SUTW)
		s0 := dqh(0, false).setup[0].Get()
		s1 := dqh(0, false).setup[1].Get()
		if nxp.USB0.USBCMD_D.HasBits(nxp.USB0_USBCMD_D_SUTW) {
			raw[0], raw[1], raw[2], raw[3] = byte(s0), byte(s0>>8), byte(s0>>16), byte(s0>>24)
			raw[4], raw[5], raw[6], raw[7] = byte(s1), byte(s1>>8), byte(s1>>16), byte(s1>>24)
			break
		}
	}
	nxp.USB0.USBCMD_D.ClearBits(nxp.USB0_USBCMD_D_SUTW)

	// A new setup cancels any transfer still pending on EP0.
	nxp.USB0.ENDPTFLUSH.Set(1<<16 | 1)
	for i := 0; nxp.USB0.ENDPTFLUSH.HasBits(1<<16 | 1); i++ {
		if i > usbSpinLimit {
			break
		}
	}

	setup := usb.NewSetup(raw[:])
	usbSetupIn = setup.BmRequestType&0x80 != 0

	// A control write has an OUT data stage. Prime EP0 OUT before the
	// dispatch so the handler can read it with ReceiveUSBControlPacket.
	if !usbSetupIn && setup.WLength > 0 {
		usbPrime(0, false, usbOutBufBase(), 64)
	}

	ok := false
	if (setup.BmRequestType & usb.REQUEST_TYPE) == usb.REQUEST_STANDARD {
		ok = handleStandardSetup(setup)
	} else {
		if setup.WIndex < uint16(len(usbSetupHandler)) && usbSetupHandler[setup.WIndex] != nil {
			ok = usbSetupHandler[setup.WIndex](setup)
		}
	}
	if !ok {
		USBDev.SetStallEPIn(0)
	}
}

// usbPrime arms one dTD for the given buffer and primes the endpoint.
// The hardware splits the transfer into max packet size packets.
func usbPrime(ep uint32, in bool, addr uintptr, size int) {
	d := dtd(ep, in)
	d.next.Set(dtdTerminate)
	d.token.Set(uint32(size)<<16 | dtdTokenIOC | dtdTokenActive)
	p := uint32(addr)
	d.pages[0].Set(p)
	d.pages[1].Set(p&^0xFFF + 0x1000)
	d.pages[2].Set(p&^0xFFF + 0x2000)
	d.pages[3].Set(p&^0xFFF + 0x3000)
	d.pages[4].Set(p&^0xFFF + 0x4000)

	q := dqh(ep, in)
	q.next.Set(uint32(uintptr(unsafe.Pointer(d))))
	q.token.Set(0)

	// Descriptor writes must reach memory before the prime register write.
	arm.DSB()

	mask := uint32(1) << ep
	if in {
		mask = 1 << (16 + ep)
	}
	// Clear a stale completion bit so it is not read as this transfer's completion.
	nxp.USB0.ENDPTCOMPLETE.Set(mask)
	// The hardware clears ENDPTPRIME bits on its own, so write the bit, do not modify.
	nxp.USB0.ENDPTPRIME.Set(mask)
	for i := 0; nxp.USB0.ENDPTPRIME.HasBits(mask); i++ {
		if i > usbSpinLimit {
			return
		}
	}
}

func initEndpoint(ep, config uint32) {
	// The ENDPTCTRL type value is 2 for bulk and 3 for interrupt.
	var t uint32
	switch config &^ (usb.EndpointIn | usb.EndpointOut) {
	case usb.ENDPOINT_TYPE_BULK:
		t = 2
	case usb.ENDPOINT_TYPE_INTERRUPT:
		t = 3
	case usb.ENDPOINT_TYPE_CONTROL:
		return // EP0 is configured in Configure
	default:
		t = 2
	}

	in := config&usb.EndpointIn != 0

	// Stop the endpoint before the dQH and dTD writes below. Record a
	// cancelled IN transfer so its completion callback runs.
	if in && dtd(ep, true).token.Get()&dtdTokenActive != 0 {
		usbTxCancelled |= 1 << ep
	}
	mask := uint32(1) << ep
	if in {
		mask = 1 << (16 + ep)
	}
	nxp.USB0.ENDPTFLUSH.Set(mask)
	for i := 0; nxp.USB0.ENDPTFLUSH.HasBits(mask); i++ {
		if i > usbSpinLimit {
			break
		}
	}
	dtd(ep, in).token.Set(0)

	if in {
		dqh(ep, true).config.Set(64<<16 | dqhZLTDisable)
		endptCtrl(ep).SetBits(t<<epctrlTXTPos | epctrlTXR | epctrlTXE)
		// Report a transfer cancelled by a bus reset as complete, now that the
		// endpoint works again. Otherwise the class driver waits forever.
		if usbTxCancelled&(1<<ep) != 0 {
			usbTxCancelled &^= 1 << ep
			if usbTxHandler[ep] != nil {
				usbTxHandler[ep]()
			}
		}
	} else {
		dqh(ep, false).config.Set(64<<16 | dqhZLTDisable)
		endptCtrl(ep).SetBits(t<<epctrlRXTPos | epctrlRXR | epctrlRXE)
		usbPrime(ep, false, usbOutBufBase()+uintptr(ep)*64, 64)
	}
}

// SendUSBInPacket sends a packet for USB (interrupt in / bulk in). It reports
// false when the data does not fit or the previous transfer is still active.
func SendUSBInPacket(ep uint32, data []byte) bool {
	ep &= 0x7F
	if ep != 0 {
		if len(data) > 64 {
			return false
		}
		// The USB interrupt handler primes the same endpoint. Keep the
		// active check and the prime together.
		mask := interrupt.Disable()
		if dtd(ep, true).token.Get()&dtdTokenActive != 0 {
			interrupt.Restore(mask)
			return false
		}
		sendUSBPacket(ep, data)
		interrupt.Restore(mask)
		return true
	}
	sendUSBPacket(ep, data)
	return true
}

//go:noinline
func sendUSBPacket(ep uint32, data []byte) {
	ep &= 0x7F
	if ep == 0 {
		n := len(data)
		if n > usbEP0InLen {
			n = usbEP0InLen
		}
		copy(ep0InXferBuf(), data[:n])
		usbPrime(0, true, usbEP0InBase(), n)
		if usbSetupIn {
			// A control read ends with an OUT status stage, also when the
			// data stage is empty. A control write ends with this IN packet.
			usbPrime(0, false, usbOutBufBase(), 64)
		}
	} else {
		n := len(data)
		if n > 64 {
			n = 64
		}
		copy(epInBuf(ep), data[:n])
		usbPrime(ep, true, usbInBufBase()+uintptr(ep)*64, n)
	}
}

// ReceiveUSBControlPacket waits for and returns the EP0 OUT data stage that
// was primed when the setup packet was dispatched.
func ReceiveUSBControlPacket() (b [cdcLineInfoSize]byte, err error) {
	for i := 0; nxp.USB0.ENDPTCOMPLETE.Get()&1 == 0; i++ {
		if i > usbSpinLimit {
			return b, ErrUSBReadTimeout
		}
	}
	nxp.USB0.ENDPTCOMPLETE.Set(1)
	arm.DSB()

	n := 64 - int((dtd(0, false).token.Get()>>16)&0x7FFF)
	if n > len(b) {
		n = len(b)
	}
	out := epOutBuf(0)
	for i := 0; i < n; i++ {
		b[i] = out[i]
	}
	return b, nil
}

// AckUsbOutTransfer re-arms an OUT endpoint after its data was consumed.
func AckUsbOutTransfer(ep uint32) {
	ep &= 0x7F
	mask := interrupt.Disable()
	usbPrime(ep, false, usbOutBufBase()+uintptr(ep)*64, 64)
	interrupt.Restore(mask)
}

func SendZlp() {
	sendUSBPacket(0, nil)
}

func handleUSBSetAddress(setup usb.Setup) bool {
	// USBADRA defers the address change until after the status stage.
	nxp.USB0.DEVICEADDR.Set(uint32(setup.WValueL)<<25 | nxp.USB0_DEVICEADDR_USBADRA)
	SendZlp()
	return true
}

// Set ENDPOINT_HALT/stall status on a USB IN endpoint.
func (dev *USBDevice) SetStallEPIn(ep uint32) {
	endptCtrl(ep & 0x7F).SetBits(epctrlTXS)
}

// Set ENDPOINT_HALT/stall status on a USB OUT endpoint.
func (dev *USBDevice) SetStallEPOut(ep uint32) {
	endptCtrl(ep & 0x7F).SetBits(epctrlRXS)
}

// Clear the ENDPOINT_HALT/stall on a USB IN endpoint.
func (dev *USBDevice) ClearStallEPIn(ep uint32) {
	ep &= 0x7F
	endptCtrl(ep).ClearBits(epctrlTXS)
	endptCtrl(ep).SetBits(epctrlTXR)
}

// Clear the ENDPOINT_HALT/stall on a USB OUT endpoint.
func (dev *USBDevice) ClearStallEPOut(ep uint32) {
	ep &= 0x7F
	endptCtrl(ep).ClearBits(epctrlRXS)
	endptCtrl(ep).SetBits(epctrlRXR)
}

// EnterBootloader starts the Tessel bootloader in DFU mode. It enters the
// bootloader with BOOT_MAGIC in r0, as jump_to_flash in the Tessel firmware.
// From an interrupt handler it enters through an exception return, so the
// bootloader runs in thread mode, see ARMv7-M ARM B1.5.8.
func EnterBootloader() {
	arm.DisableInterrupts()
	arm.SYST.SYST_CSR.Set(0)
	for i := range arm.NVIC.ICER {
		arm.NVIC.ICER[i].Set(0xFFFFFFFF)
		arm.NVIC.ICPR[i].Set(0xFFFFFFFF)
	}
	nxp.RGU.RESET_CTRL0.Set(nxp.RGU_RESET_CTRL0_USB0_RST)
	arm.SCB.VTOR.Set(0x14000000)
	arm.Asm(`
		mrs r3, ipsr
		movw r12, #0x0000
		movt r12, #0x1400
		ldr r1, [r12]
		ldr r2, [r12, #4]
		movw r0, #0xBBBB
		movt r0, #0xBB5A
		cbnz r3, 1f
		movs r3, #0
		msr control, r3
		isb
		msr msp, r1
		bx r2
	1:
		sub r1, r1, #32
		str r0, [r1]
		movs r3, #0
		str r3, [r1, #4]
		str r3, [r1, #8]
		str r3, [r1, #12]
		str r3, [r1, #16]
		str r3, [r1, #20]
		bic r2, r2, #1
		str r2, [r1, #24]
		mov r3, #0x01000000
		str r3, [r1, #28]
		msr msp, r1
		mvn r3, #6
		bx r3
	`)
	for {
	}
}
