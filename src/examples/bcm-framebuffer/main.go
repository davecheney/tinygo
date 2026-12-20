// Allocates a framebuffer from the VideoCore firmware and draws a test pattern:
// a white border, eight colour bars and a grey ramp.
// https://github.com/raspberrypi/firmware/wiki/Mailbox-property-interface
package main

import (
	"device/arm"
	"device/bcm"
	"unsafe"
)

func main() {
	size := []uint32{0, 0, 0x00040003, 8, 0, 0, 0, 0}
	if err := bcm.Mailbox0.Property(size); err != nil {
		println("get display size:", err.Error())
		return
	}
	width, height := size[5], size[6]

	msg := []uint32{
		0, 0,
		0x00048003, 8, 8, width, height, // set physical size
		0x00048004, 8, 8, width, height, // set virtual size
		0x00048005, 4, 4, 32, // set depth
		0x00048006, 4, 4, 1, // set pixel order RGB
		0x00040001, 8, 4, 16, 0, // allocate buffer, 16-byte aligned
		0x00040008, 4, 0, 0, // get pitch
		0,
	}
	if err := bcm.Mailbox0.Property(msg); err != nil {
		println("allocate framebuffer:", err.Error())
		return
	}
	width, height = msg[5], msg[6]
	depth, order := msg[15], msg[19]
	// The firmware returns a bus address, clear the alias bits.
	base := uintptr(msg[23] &^ 0xc0000000)
	length := msg[24]
	pitch := msg[28]
	println("framebuffer", width, "x", height, "depth", depth, "order", order, "pitch", pitch)
	println("base", base, "size", length)
	if depth != 32 || base == 0 || pitch < width*4 || length < pitch*height {
		println("unexpected framebuffer")
		return
	}

	fb := unsafe.Slice((*uint32)(unsafe.Pointer(base)), length/4)
	stride := pitch / 4
	bars := []uint32{0xffffff, 0xffff00, 0x00ffff, 0x00ff00, 0xff00ff, 0xff0000, 0x0000ff, 0x000000}
	ramp := height * 3 / 4
	for y := uint32(0); y < height; y++ {
		row := fb[y*stride : y*stride+width]
		for x := range row {
			var c uint32
			if y < ramp {
				c = bars[uint32(x)*uint32(len(bars))/width]
			} else {
				g := uint32(x) * 256 / width
				c = g<<16 | g<<8 | g
			}
			if x == 0 || uint32(x) == width-1 || y == 0 || y == height-1 {
				c = 0xffffff
			}
			row[x] = c
		}
	}
	arm.CleanDCache(base, uintptr(length))
	println("done")
}
