//go:build mac_toolbox

package mac

import "unsafe"

// Window is the address of a window record, which starts with a GrafPort.
type Window uintptr

// Menu is the handle of a menu.
type Menu uintptr

// WindowPart is the part of the screen that FindWindow reports.
type WindowPart uint16

const (
	InDesk    WindowPart = 0
	InMenuBar WindowPart = 1
	InContent WindowPart = 3
	InDrag    WindowPart = 4
	InGoAway  WindowPart = 6
)

// Kinds of window for NewWindow.
const (
	DocumentWindow = 0 // with a size box
	FixedWindow    = 4 // without a size box
)

// Event is an event record. See Inside Macintosh volume I, chapter 8 "The Toolbox
// Event Manager".
type Event struct {
	What      uint16
	Message   [2]uint16
	When      [2]uint16
	Where     Point
	Modifiers uint16
}

const (
	MouseDown   = 1
	UpdateEvent = 6

	EveryEvent = 0xffff
)

// Window returns the window of an update event.
func (e *Event) Window() Window {
	return Window(e.Message[0])<<16 | Window(e.Message[1])
}

func (w Window) words() (high, low uint16) {
	return uint16(w >> 16), uint16(w)
}

func boolWord(b bool) uint16 {
	if b {
		return 0x0100
	}
	return 0
}

// InitWindows starts the Window Manager. It draws the desktop and an empty menu
// bar.
func InitWindows() {
	call(0xa912)
}

// NewWindow creates a window in front of the others.
func NewWindow(bounds *Rect, title string, visible bool, kind int16, goAway bool) Window {
	t := unsafe.Pointer(pascalString(title))
	b := unsafe.Pointer(bounds)
	return Window(callLong(0xa913,
		0, 0, // refCon
		boolWord(goAway),
		0xffff, 0xffff, // in front of all windows
		uint16(kind),
		boolWord(visible),
		high(t), low(t),
		high(b), low(b),
		0, 0, // allocate the record in the heap
	))
}

func (w Window) call(trap uint32) {
	h, l := w.words()
	call(trap, h, l)
}

func (w Window) Show()        { w.call(0xa915) }
func (w Window) Hide()        { w.call(0xa916) }
func (w Window) Select()      { w.call(0xa91f) }
func (w Window) SetPort()     { w.call(0xa873) }
func (w Window) BeginUpdate() { w.call(0xa922) }
func (w Window) EndUpdate()   { w.call(0xa923) }

// Dispose closes the window and releases its memory. If it is the current port,
// set another one before the next drawing call.
func (w Window) Dispose() { w.call(0xa914) }

// FrontWindow returns the first visible window, or zero if there is none.
func FrontWindow() Window {
	return Window(callLong(0xa924))
}

// Drag moves the window with the mouse until the button is up.
func (w Window) Drag(start Point, limits *Rect) {
	h, l := w.words()
	p := unsafe.Pointer(limits)
	call(0xa925, high(p), low(p), uint16(start.V), uint16(start.H), h, l)
}

// TrackGoAway follows the mouse in the close box. It returns whether the button
// went up inside the box.
func (w Window) TrackGoAway(start Point) bool {
	h, l := w.words()
	return callWord(0xa91e, uint16(start.V), uint16(start.H), h, l)>>8 != 0
}

// FindWindow returns what is at a point of the screen.
func FindWindow(p Point) (WindowPart, Window) {
	var w Window
	ptr := unsafe.Pointer(&w)
	part := callWord(0xa92c, high(ptr), low(ptr), uint16(p.V), uint16(p.H))
	return WindowPart(part), *(*Window)(ptr)
}

// GetNextEvent returns whether there is an event for the program.
func GetNextEvent(mask uint16, e *Event) bool {
	p := unsafe.Pointer(e)
	return callWord(0xa970, high(p), low(p), mask)>>8 != 0
}

// InitMenus starts the Menu Manager with an empty menu bar.
func InitMenus() {
	call(0xa930)
	low16(lowMenuFlash).Set(3)
}

// NewMenu creates a menu. The items have a semicolon between them.
func NewMenu(id int16, title, items string) Menu {
	t := unsafe.Pointer(pascalString(title))
	menu := callLong(0xa931, high(t), low(t), uint16(id))
	if menu != 0 {
		p := unsafe.Pointer(pascalString(items))
		call(0xa933, high(p), low(p), uint16(menu>>16), uint16(menu))
	}
	return Menu(menu)
}

// Insert adds the menu at the end of the menu bar.
func (m Menu) Insert() {
	call(0xa935, 0, uint16(m>>16), uint16(m))
}

func DrawMenuBar() {
	call(0xa937)
}

// MenuSelect follows the mouse in the menu bar until the button is up. It
// returns zeros if there is no selection.
func MenuSelect(start Point) (menu, item int16) {
	result := callLong(0xa93d, uint16(start.V), uint16(start.H))
	return int16(result >> 16), int16(result)
}

// UnhighlightMenu shows the title of the selected menu as normal.
func UnhighlightMenu() {
	call(0xa938, 0)
}
