//go:build mac_toolbox

// Package mac calls the Toolbox in the ROM of a classic Macintosh, without Mac OS.
//
// Toolbox calls are not safe for concurrent use. A goroutine must not yield
// between calls that depend on the current port, for example to move the pen and
// to draw.
package mac

import (
	"device/m68k"
	"runtime/volatile"
	"strconv"
	"unsafe"
)

// Low memory globals, see Inside Macintosh volume III, appendix D.
const (
	lowHeapEnd      = 0x114
	lowApplLimit    = 0x130
	lowBootDrive    = 0x210
	lowJGNEFilter   = 0x29a
	lowSysZone      = 0x2a6
	lowApplZone     = 0x2aa
	lowEjectNotify  = 0x338
	lowIAZNotify    = 0x33c
	lowCurrentA5    = 0x904
	lowDragHook     = 0x9f6
	lowMenuFlash    = 0xa24
	lowMBarHook     = 0xa2c
	lowMenuHook     = 0xa30
	lowDeskHook     = 0xa6c
	lowSysResName   = 0xad8
	lowResErrProc   = 0xaf2
	lowROMMapInsert = 0xb9e
)

func low16(addr uintptr) *volatile.Register16 {
	return (*volatile.Register16)(unsafe.Pointer(addr))
}

func low32(addr uintptr) *volatile.Register32 {
	return (*volatile.Register32)(unsafe.Pointer(addr))
}

//go:noescape
//export tinygo_macToolbox
func toolbox(trap uint32, args *uint16, argWords uint32, result *uint16, resultWords uint32)

//go:noescape
//export tinygo_macOS
func osTrap(trap, d0 uint32, a0 unsafe.Pointer) uint32

//go:extern tinygo_macA5
var a5World [64]byte

//go:extern tinygo_macSysError
var sysErrorHandler [0]byte

// call runs a Toolbox procedure. The arguments are in the order of the stack,
// which starts with the last one.
func call(trap uint32, args ...uint16) {
	if len(args) == 0 {
		toolbox(trap, nil, 0, nil, 0)
		return
	}
	toolbox(trap, &args[0], uint32(len(args)), nil, 0)
}

func callPtr(trap uint32, p unsafe.Pointer) {
	call(trap, high(p), low(p))
}

// callWord runs a Toolbox function with a result of 16 bits.
func callWord(trap uint32, args ...uint16) uint16 {
	var result uint16
	if len(args) == 0 {
		toolbox(trap, nil, 0, &result, 1)
	} else {
		toolbox(trap, &args[0], uint32(len(args)), &result, 1)
	}
	return result
}

// callLong runs a Toolbox function with a result of 32 bits.
func callLong(trap uint32, args ...uint16) uint32 {
	var result [2]uint16
	if len(args) == 0 {
		toolbox(trap, nil, 0, &result[0], 2)
	} else {
		toolbox(trap, &args[0], uint32(len(args)), &result[0], 2)
	}
	return uint32(result[0])<<16 | uint32(result[1])
}

// high and low return the words of a pointer for the argument list.
func high(p unsafe.Pointer) uint16 { return uint16(uintptr(p) >> 16) }
func low(p unsafe.Pointer) uint16  { return uint16(uintptr(p)) }

// pascalString returns a string with its length in the first byte.
func pascalString(s string) *[256]byte {
	buf := new([256]byte)
	buf[0] = byte(copy(buf[1:], s))
	return buf
}

//export tinygo_handleSysError
func handleSysError(code, pc uint32) {
	m68k.DisableInterrupts()
	print("\nfatal error: system error ", int16(code), " at pc ", unsafe.Pointer(uintptr(pc)))
	for {
	}
}

// Error is the result of a call that failed during Init.
type Error struct {
	Call string
	Code int16
}

func (e *Error) Error() string {
	return "mac: " + e.Call + " failed with result " + strconv.Itoa(int(e.Code))
}

// Init starts the parts of the ROM that a system disk starts: QuickDraw, the
// event queue, the File Manager with the boot disk, the Resource Manager with the
// System file, and the Font Manager. Call it before all other functions.
func Init() error {
	// SetToolTrapAddress of SysError, see Inside Macintosh volume IV, chapter
	// "The Operating System Utilities".
	osTrap(0xa647, 0xa9c9, unsafe.Pointer(&sysErrorHandler))
	low32(lowCurrentA5).Set(uint32(uintptr(unsafe.Pointer(&a5World))))
	clearHooks()

	// SetApplBase makes the system heap larger. InitFS needs more than the initial
	// 15K.
	const systemHeapSize = 128 * 1024
	systemZone := uintptr(low32(lowSysZone).Get())
	osTrap(0xa057, 0, unsafe.Pointer(systemZone+systemHeapSize))
	initZone()
	initGraf()

	// The queues and tables of the operating system are in the system heap.
	setZone(systemZone)
	osTrap(0xa06d, 20, nil)                  // InitEvents, 20 events
	result := int16(osTrap(0xa06c, 10, nil)) // InitFS, 10 open files
	if result != 0 {
		return &Error{"InitFS", result}
	}
	var pb [40]uint16
	// ioVRefNum, see Inside Macintosh volume IV, chapter 19 "The File Manager".
	pb[11] = low16(lowBootDrive).Get()
	result = int16(osTrap(0xa00f, 0, unsafe.Pointer(&pb)))
	if result != 0 {
		return &Error{"MountVol", result}
	}
	setZone(uintptr(unsafe.Pointer(&zone)))

	const name = "\x06System"
	for i := range len(name) {
		(*volatile.Register8)(unsafe.Pointer(uintptr(lowSysResName + i))).Set(name[i])
	}
	if file := int16(callWord(0xa995)); file <= 0 {
		return &Error{"InitResources", file}
	}

	// InitFonts gets the system font from the ROM.
	UseROMResources()
	call(0xa8fe)
	return nil
}

// clearHooks clears the hooks that have an odd address. The ROM does not
// initialize all of them, and would call them.
func clearHooks() {
	for _, addr := range [...]uintptr{
		lowEjectNotify, lowIAZNotify, lowResErrProc, lowJGNEFilter,
		lowMBarHook, lowMenuHook, lowDragHook, lowDeskHook,
	} {
		if low32(addr).Get()&1 != 0 {
			low32(addr).Set(0)
		}
	}
}

// zone is the application heap of the Memory Manager. It contains the windows,
// the menus and the regions.
var zone [8 * 1024]uint32

// initZone makes zone the application heap, which can not grow.
func initZone() {
	params := struct {
		start, limit unsafe.Pointer
		moreMasters  uint16
		growZone     [2]uint16 // nil
	}{
		start:       unsafe.Pointer(&zone),
		limit:       unsafe.Add(unsafe.Pointer(&zone), unsafe.Sizeof(zone)),
		moreMasters: 16,
	}
	osTrap(0xa019, 0, unsafe.Pointer(&params))
	low32(lowApplZone).Set(uint32(uintptr(params.start)))
	low32(lowHeapEnd).Set(uint32(uintptr(params.limit)))
	low32(lowApplLimit).Set(uint32(uintptr(params.limit)))
}

// setZone makes a zone the current one.
func setZone(zone uintptr) {
	osTrap(0xa01b, 0, unsafe.Pointer(zone))
}

// UseROMResources makes the next Resource Manager call search the ROM first. See
// Inside Macintosh volume IV, chapter "The Resource Manager".
func UseROMResources() {
	low16(lowROMMapInsert).Set(0xffff)
}

// Handle is a pointer to a pointer to memory that the Memory Manager can move.
type Handle uintptr

// GetResource returns a resource, or zero if there is none. The type has four
// characters.
func GetResource(kind string, id int16) Handle {
	return Handle(callLong(0xa9a0, uint16(id),
		uint16(kind[0])<<8|uint16(kind[1]), uint16(kind[2])<<8|uint16(kind[3])))
}

// GetString returns a string resource, or an empty string if there is none.
func GetString(id int16) string {
	handle := GetResource("STR ", id)
	if handle == 0 {
		return ""
	}
	p := *(**[256]byte)(unsafe.Pointer(uintptr(handle)))
	if p == nil {
		return ""
	}
	return string(p[1 : 1+int(p[0])])
}

// Button returns whether the mouse button is down.
func Button() bool {
	return callWord(0xa974)>>8 != 0
}

// GetMouse returns the position of the mouse in the current port.
func GetMouse() Point {
	var p Point
	callPtr(0xa972, unsafe.Pointer(&p))
	return p
}
