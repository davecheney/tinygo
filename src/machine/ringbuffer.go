package machine

import "internal/ringbuffer"

// bufferSize is the number of bytes that a RingBuffer holds.
const bufferSize = ringbuffer.Size

// RingBuffer keeps the machine.RingBuffer name for existing users.
type RingBuffer = ringbuffer.Buffer

// NewRingBuffer returns a new ring buffer.
func NewRingBuffer() *RingBuffer {
	return &RingBuffer{}
}
