//go:build mac_toolbox

package mac

import "unsafe"

// Point is a position in a port.
type Point struct {
	V, H int16
}

// Rect is a rectangle without its bottom and right edge.
type Rect struct {
	Top, Left, Bottom, Right int16
}

// Pattern is a bit image of 8 by 8 pixels.
type Pattern [8]byte

// Patterns with the values of the QuickDraw globals.
var (
	Black  = Pattern{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	Gray   = Pattern{0xaa, 0x55, 0xaa, 0x55, 0xaa, 0x55, 0xaa, 0x55}
	LtGray = Pattern{0x88, 0x22, 0x88, 0x22, 0x88, 0x22, 0x88, 0x22}
)

// GrafPort is the drawing environment of QuickDraw.
type GrafPort struct {
	_ [27]uint32
}

// PenMode is a transfer mode for lines and shapes.
type PenMode int16

const (
	PatCopy PenMode = 8
	PatXor  PenMode = 10
)

// initGraf starts QuickDraw.
func initGraf() {
	// thePort is the last of the QuickDraw globals, directly below A5.
	callPtr(0xa86e, unsafe.Add(unsafe.Pointer(&a5World), -4))
}

// OpenPort initializes a port for the whole screen and makes it the current one.
// The port must be a package variable, because QuickDraw keeps its address.
func OpenPort(port *GrafPort) {
	callPtr(0xa86f, unsafe.Pointer(port))
}

// SetPort makes a port the current one.
func SetPort(port *GrafPort) {
	callPtr(0xa873, unsafe.Pointer(port))
}

// InitCursor shows the arrow cursor, which follows the mouse.
func InitCursor() {
	call(0xa850)
}

// PenNormal sets a black pen of one pixel that replaces the background.
func PenNormal() {
	call(0xa89e)
}

func PenSize(width, height int16) {
	call(0xa89b, uint16(height), uint16(width))
}

func SetPenMode(mode PenMode) {
	call(0xa89c, uint16(mode))
}

func MoveTo(h, v int16) {
	call(0xa893, uint16(v), uint16(h))
}

func LineTo(h, v int16) {
	call(0xa891, uint16(v), uint16(h))
}

func FrameRect(r *Rect) {
	callPtr(0xa8a1, unsafe.Pointer(r))
}

func PaintRect(r *Rect) {
	callPtr(0xa8a2, unsafe.Pointer(r))
}

func EraseRect(r *Rect) {
	callPtr(0xa8a3, unsafe.Pointer(r))
}

func FillRect(r *Rect, pattern *Pattern) {
	rect, pat := unsafe.Pointer(r), unsafe.Pointer(pattern)
	call(0xa8a5, high(pat), low(pat), high(rect), low(rect))
}

func FrameOval(r *Rect) {
	callPtr(0xa8b7, unsafe.Pointer(r))
}

func PaintOval(r *Rect) {
	callPtr(0xa8b8, unsafe.Pointer(r))
}

// TextFont selects a font. Font 0 is the system font.
func TextFont(font int16) {
	call(0xa887, uint16(font))
}

// DrawString draws at most 255 bytes of text at the pen.
func DrawString(s string) {
	callPtr(0xa884, unsafe.Pointer(pascalString(s)))
}
