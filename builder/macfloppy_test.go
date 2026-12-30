package builder

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"testing"
)

func TestMacFloppyImage(t *testing.T) {
	rom := make([]byte, 1024+5000)
	for i := range rom {
		rom[i] = byte(i * 7)
	}
	copy(rom, "LK")
	image, err := macFloppyImage(rom)
	if err != nil {
		t.Fatal(err)
	}
	if len(image) != 800*1024 {
		t.Fatalf("image size is %d", len(image))
	}
	if !bytes.Equal(image[:1024], rom[:1024]) {
		t.Error("boot block differs")
	}
	if !bytes.Equal(image[0x800:][:5000], rom[1024:]) {
		t.Error("program differs")
	}

	be := binary.BigEndian
	mdb := image[1024:1536]
	if !bytes.Equal(mdb, image[len(image)-1024:][:512]) {
		t.Error("copy of the volume information differs")
	}
	blocks := int(be.Uint16(mdb[18:]))
	start := int(be.Uint16(mdb[28:]))
	free := int(be.Uint16(mdb[34:]))
	if start*512 < 0x800+5000 {
		t.Errorf("allocation blocks start at sector %d, inside the program", start)
	}
	if start+blocks != 1598 {
		t.Errorf("allocation blocks end at sector %d", start+blocks)
	}
	system := image[(start+2*macTreeNodes)*512:][:512]
	if text := "Hello from the TinyGo System file!"; !bytes.Contains(system, []byte(text)) {
		t.Error("System file has no string resource")
	}
	used := 0
	for _, b := range image[1536:2048] {
		used += bits.OnesCount8(b)
	}
	if used != blocks-free {
		t.Errorf("bitmap has %d used blocks, volume information has %d", used, blocks-free)
	}
}

func TestMacFloppyImageErrors(t *testing.T) {
	if _, err := macFloppyImage(make([]byte, 2048)); err == nil {
		t.Error("no error for a program without a boot block")
	}
	large := make([]byte, 800*1024)
	copy(large, "LK")
	if _, err := macFloppyImage(large); err == nil {
		t.Error("no error for a program that is too large")
	}
}
