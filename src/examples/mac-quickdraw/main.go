// This example draws with QuickDraw from the ROM of a classic Macintosh. Build
// it with tinygo build -target=mac-toolbox -o quickdraw.dsk examples/mac-quickdraw
package main

import (
	"device/mac"
	"time"
)

var port mac.GrafPort

var (
	paper = mac.Rect{Top: 20, Left: 20, Bottom: 322, Right: 340}
	court = mac.Rect{Top: 20, Left: 360, Bottom: 160, Right: 492}
)

func main() {
	if err := mac.Init(); err != nil {
		println(err.Error())
		return
	}
	mac.OpenPort(&port)
	mac.InitCursor()
	drawDesktop()

	go bounce()
	follow()
}

func drawDesktop() {
	desk := mac.Rect{Top: 0, Left: 0, Bottom: 342, Right: 512}
	mac.PenNormal()
	mac.FillRect(&desk, &mac.Gray)
	for _, r := range []*mac.Rect{&paper, &court} {
		shadow := mac.Rect{Top: r.Top + 3, Left: r.Left + 3, Bottom: r.Bottom + 3, Right: r.Right + 3}
		mac.PaintRect(&shadow)
		mac.EraseRect(r)
		mac.FrameRect(r)
	}
	for i := int16(0); i < 3; i++ {
		mac.FrameOval(&mac.Rect{Top: 60 + 10*i, Left: 40 + 10*i, Bottom: 120 - 10*i, Right: 140 - 10*i})
	}
	mac.MoveTo(170, 120)
	mac.LineTo(210, 60)
	mac.LineTo(250, 120)
	mac.LineTo(170, 120)
	mac.TextFont(0)
	mac.MoveTo(40, 45)
	mac.DrawString(mac.GetString(128))
	mac.MoveTo(40, 310)
	mac.DrawString("Draw here with the mouse.")
}

// bounce moves a ball while another goroutine follows the mouse.
func bounce() {
	const size = 16
	h, v := court.Left+20, court.Top+10
	dh, dv := int16(3), int16(2)
	ball := func() {
		mac.PenNormal()
		mac.SetPenMode(mac.PatXor)
		mac.PaintOval(&mac.Rect{Top: v, Left: h, Bottom: v + size, Right: h + size})
	}
	ball()
	for {
		time.Sleep(30 * time.Millisecond)
		ball()
		h += dh
		v += dv
		if h <= court.Left || h+size >= court.Right {
			dh = -dh
			h += 2 * dh
		}
		if v <= court.Top || v+size >= court.Bottom {
			dv = -dv
			v += 2 * dv
		}
		ball()
	}
}

// follow draws a line on the paper while the mouse button is down.
func follow() {
	last := mac.GetMouse()
	wasDown := false
	for {
		p, down := mac.GetMouse(), mac.Button()
		if !wasDown {
			last = p
		}
		if down && inside(last) && inside(p) {
			mac.PenNormal()
			mac.PenSize(2, 2)
			mac.MoveTo(last.H, last.V)
			mac.LineTo(p.H, p.V)
		}
		last, wasDown = p, down
		time.Sleep(time.Millisecond)
	}
}

// inside returns whether a pen of 2 by 2 pixels stays on the paper.
func inside(p mac.Point) bool {
	return p.H > paper.Left && p.H < paper.Right-3 && p.V > paper.Top && p.V < paper.Bottom-3
}
