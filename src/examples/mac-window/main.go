// This example opens windows with a menu bar on a classic Macintosh. Build it with
// tinygo build -target=mac-toolbox -o window.dsk examples/mac-window
package main

import (
	"device/mac"
	"strconv"
	"time"
)

const (
	windowMenu = 1
	ballMenu   = 2

	width, height = 240, 140
	maxWindows    = 8
	maxBalls      = 12
)

// court is the part of a window that contains the balls.
var court = mac.Rect{Top: 30, Left: 10, Bottom: height - 10, Right: width - 10}

type ball struct {
	h, v, dh, dv, size int16
}

// ballWindow is a window with balls, which a goroutine moves.
type ballWindow struct {
	mac.Window
	number int
	balls  []ball
	moving bool
	closed bool
}

var (
	windows []*ballWindow
	opened  int

	// port is the current port when there is no window.
	port mac.GrafPort
)

func main() {
	if err := mac.Init(); err != nil {
		println(err.Error())
		return
	}
	mac.InitWindows()
	mac.InitMenus()
	mac.NewMenu(windowMenu, "Window", "New;Close").Insert()
	mac.NewMenu(ballMenu, "Ball", "Add;Remove;(-;Go;Stop").Insert()
	mac.DrawMenuBar()
	mac.OpenPort(&port)
	mac.InitCursor()

	// The windows overlap, to show that the balls stay behind the front window.
	for i, p := range []mac.Point{{V: 171, H: 241}, {V: 70, H: 50}, {V: 186, H: 38}} {
		newWindow(p, 3+i)
	}
	events()
}

func events() {
	screen := mac.Rect{Top: 24, Left: 4, Bottom: 338, Right: 508}
	for {
		var e mac.Event
		if !mac.GetNextEvent(mac.EveryEvent, &e) {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		switch e.What {
		case mac.UpdateEvent:
			if w := find(e.Window()); w != nil {
				w.update()
			}
		case mac.MouseDown:
			part, w := mac.FindWindow(e.Where)
			switch part {
			case mac.InMenuBar:
				selected(mac.MenuSelect(e.Where))
				mac.UnhighlightMenu()
			case mac.InDrag:
				w.Drag(e.Where, &screen)
			case mac.InGoAway:
				if w.TrackGoAway(e.Where) {
					find(w).close()
				}
			case mac.InContent:
				w.Select()
			}
		}
	}
}

func selected(menu, item int16) {
	if menu == windowMenu && item == 1 {
		offset := int16(opened%maxWindows) * 20
		newWindow(mac.Point{V: 50 + offset, H: 20 + offset*3/2}, 1)
		return
	}
	w := find(mac.FrontWindow())
	if w == nil {
		return
	}
	switch {
	case menu == windowMenu:
		w.close()
	case item == 1:
		w.add()
	case item == 2:
		w.remove()
	default:
		w.moving = item == 4
	}
}

func find(window mac.Window) *ballWindow {
	for _, w := range windows {
		if w.Window == window {
			return w
		}
	}
	return nil
}

// newWindow opens a window with its top left corner at p.
func newWindow(p mac.Point, balls int) {
	if len(windows) == maxWindows {
		return
	}
	bounds := mac.Rect{Top: p.V, Left: p.H, Bottom: p.V + height, Right: p.H + width}
	opened++
	window := mac.NewWindow(&bounds, "TinyGo "+strconv.Itoa(opened), true, mac.FixedWindow, true)
	if window == 0 {
		return
	}
	w := &ballWindow{Window: window, number: opened, moving: true}
	windows = append(windows, w)
	for range balls {
		w.add()
	}
	go w.bounce()
}

func (w *ballWindow) close() {
	if w == nil {
		return
	}
	w.closed = true
	for i := range windows {
		if windows[i] == w {
			windows = append(windows[:i], windows[i+1:]...)
			break
		}
	}
	mac.SetPort(&port)
	w.Dispose()
}

func (w *ballWindow) add() {
	if len(w.balls) == maxBalls {
		return
	}
	n := int16((w.number*5 + len(w.balls)) % 100)
	b := ball{
		h:    court.Left + 1 + n*37%180,
		v:    court.Top + 1 + n*23%70,
		dh:   2 + n%4,
		dv:   1 + n%3,
		size: 10 + n*5%16,
	}
	if n%2 != 0 {
		b.dh = -b.dh
	}
	w.balls = append(w.balls, b)
	w.SetPort()
	b.draw()
	w.drawCount()
}

func (w *ballWindow) remove() {
	n := len(w.balls)
	if n == 0 {
		return
	}
	w.SetPort()
	w.balls[n-1].draw()
	w.balls = w.balls[:n-1]
	w.drawCount()
}

func (w *ballWindow) update() {
	w.BeginUpdate()
	w.SetPort()
	mac.EraseRect(&mac.Rect{Bottom: height, Right: width})
	mac.PenNormal()
	frame := mac.Rect{Top: court.Top - 1, Left: court.Left - 1, Bottom: court.Bottom + 1, Right: court.Right + 1}
	mac.FrameRect(&frame)
	w.drawCount()
	for i := range w.balls {
		w.balls[i].draw()
	}
	w.EndUpdate()
}

func (w *ballWindow) drawCount() {
	mac.EraseRect(&mac.Rect{Top: 4, Left: 10, Bottom: 24, Right: width})
	mac.TextFont(0)
	mac.MoveTo(10, 19)
	mac.DrawString("Balls: " + strconv.Itoa(len(w.balls)))
}

// draw draws the ball, or removes it when it is there.
func (b *ball) draw() {
	mac.PenNormal()
	mac.SetPenMode(mac.PatXor)
	mac.PaintOval(&mac.Rect{Top: b.v, Left: b.h, Bottom: b.v + b.size, Right: b.h + b.size})
	mac.PenNormal()
}

func (b *ball) move() {
	b.h += b.dh
	b.v += b.dv
	if b.h < court.Left || b.h+b.size > court.Right {
		b.dh = -b.dh
		b.h += 2 * b.dh
	}
	if b.v < court.Top || b.v+b.size > court.Bottom {
		b.dv = -b.dv
		b.v += 2 * b.dv
	}
}

// bounce moves the balls of one window. Other goroutines move the balls of the
// other windows and handle the events.
func (w *ballWindow) bounce() {
	for {
		time.Sleep(30 * time.Millisecond)
		if w.closed {
			return
		}
		if !w.moving {
			continue
		}
		w.SetPort()
		for i := range w.balls {
			b := &w.balls[i]
			b.draw()
			b.move()
			b.draw()
		}
	}
}
