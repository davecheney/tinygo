package builder

import (
	"encoding/binary"
	"fmt"
	"os"
)

const (
	macSectorSize   = 512
	macFloppyBlocks = 1600 // 800K double sided disk

	// First sector of the program. targets/mac-classic.S reads from this offset.
	macProgramBlock = 4

	// Number of 512-byte nodes in each B-tree file.
	macTreeNodes = 4

	// The two B-trees and one block for the System file.
	macUsedBlocks = 2*macTreeNodes + 1

	macSystemFileID = 16

	// Fixed date, to make reproducible images: 1 January 1984.
	macDate = 80 * 365.25 * 24 * 60 * 60
)

// makeMacFloppy converts an ELF file to a bootable 800K floppy disk image.
//
// The disk is an HFS volume with only a System file, which the Resource Manager
// of the ROM opens. The program is between the volume bitmap and the first
// allocation block, where HFS has no data. See Inside Macintosh: Files,
// chapter 2 "File Manager", section "Data Organization on Volumes".
func makeMacFloppy(infile, outfile string) error {
	_, rom, err := extractROM(infile)
	if err != nil {
		return err
	}
	image, err := macFloppyImage(rom)
	if err != nil {
		return err
	}
	return os.WriteFile(outfile, image, 0666)
}

// macFloppyImage returns the disk image for a boot block of 1024 bytes with the
// program directly after it.
func macFloppyImage(rom []byte) ([]byte, error) {
	const bootSize = 2 * macSectorSize
	if len(rom) < bootSize || rom[0] != 'L' || rom[1] != 'K' {
		return nil, fmt.Errorf("program does not start with a Macintosh boot block")
	}
	program := rom[bootSize:]
	allocStart := macProgramBlock + (len(program)+macSectorSize-1)/macSectorSize
	// The last two sectors have the copy of the volume information.
	allocBlocks := macFloppyBlocks - 2 - allocStart
	if allocBlocks < macUsedBlocks {
		return nil, fmt.Errorf("program of %d bytes does not fit on an 800K floppy disk", len(program))
	}

	image := make([]byte, macFloppyBlocks*macSectorSize)
	copy(image, rom[:bootSize])
	copy(image[macProgramBlock*macSectorSize:], program)

	const volumeName = "TinyGo"
	be := binary.BigEndian

	// Master directory block.
	mdb := image[2*macSectorSize:][:macSectorSize]
	be.PutUint16(mdb[0:], 0x4244)                             // drSigWord
	be.PutUint32(mdb[2:], macDate)                            // drCrDate
	be.PutUint32(mdb[6:], macDate)                            // drLsMod
	be.PutUint16(mdb[10:], 0x0100)                            // drAtrb, unmounted
	be.PutUint16(mdb[12:], 1)                                 // drNmFls
	be.PutUint16(mdb[14:], 3)                                 // drVBMSt
	be.PutUint16(mdb[18:], uint16(allocBlocks))               // drNmAlBlks
	be.PutUint32(mdb[20:], macSectorSize)                     // drAlBlkSiz
	be.PutUint32(mdb[24:], 4*macSectorSize)                   // drClpSiz
	be.PutUint16(mdb[28:], uint16(allocStart))                // drAlBlSt
	be.PutUint32(mdb[30:], macSystemFileID+1)                 // drNxtCNID
	be.PutUint16(mdb[34:], uint16(allocBlocks-macUsedBlocks)) // drFreeBks
	mdb[36] = byte(len(volumeName))                           // drVN
	copy(mdb[37:], volumeName)
	be.PutUint32(mdb[74:], macTreeNodes*macSectorSize)  // drXTClpSiz
	be.PutUint32(mdb[78:], macTreeNodes*macSectorSize)  // drCTClpSiz
	be.PutUint32(mdb[84:], 1)                           // drFilCnt
	be.PutUint32(mdb[130:], macTreeNodes*macSectorSize) // drXTFlSize
	be.PutUint16(mdb[134:], 0)                          // drXTExtRec
	be.PutUint16(mdb[136:], macTreeNodes)
	be.PutUint32(mdb[146:], macTreeNodes*macSectorSize) // drCTFlSize
	be.PutUint16(mdb[150:], macTreeNodes)               // drCTExtRec
	be.PutUint16(mdb[152:], macTreeNodes)
	copy(image[(macFloppyBlocks-2)*macSectorSize:], mdb)

	// Volume bitmap. The files use the first allocation blocks.
	bitmap := image[3*macSectorSize:]
	for i := range macUsedBlocks {
		bitmap[i/8] |= 0x80 >> (i % 8)
	}

	extents := image[allocStart*macSectorSize:]
	catalog := extents[macTreeNodes*macSectorSize:]
	macTreeHeader(extents, 7, 0)
	macTreeHeader(catalog, 37, 3)
	resources := macSystemResources()
	copy(catalog[macTreeNodes*macSectorSize:], resources)

	// The catalog has the root directory, its thread record and the System file.
	rootDir := make([]byte, 70)
	rootDir[0] = 1                      // cdrType, directory
	be.PutUint16(rootDir[4:], 1)        // dirVal
	be.PutUint32(rootDir[6:], 2)        // dirDirID
	be.PutUint32(rootDir[10:], macDate) // dirCrDat
	be.PutUint32(rootDir[14:], macDate) // dirMdDat
	thread := make([]byte, 46)
	thread[0] = 3                // cdrType, directory thread
	be.PutUint32(thread[10:], 1) // thdParID
	thread[14] = byte(len(volumeName))
	copy(thread[15:], volumeName)
	system := make([]byte, 102)
	system[0] = 2                                     // cdrType, file
	copy(system[4:], "ZSYSMACS")                      // filUsrWds, type and creator
	be.PutUint32(system[20:], macSystemFileID)        // filFlNum
	be.PutUint32(system[36:], uint32(len(resources))) // filRLgLen
	be.PutUint32(system[40:], macSectorSize)          // filRPyLen
	be.PutUint32(system[44:], macDate)                // filCrDat
	be.PutUint32(system[48:], macDate)                // filMdDat
	be.PutUint16(system[86:], 2*macTreeNodes)         // filRExtRec
	be.PutUint16(system[88:], 1)

	leaf := catalog[macSectorSize:][:macSectorSize]
	leaf[8] = 0xff // ndType, leaf node
	leaf[9] = 1    // ndNHeight
	be.PutUint16(leaf[10:], 3)
	offset := 14
	for i, record := range [][]byte{
		append(macCatalogKey(1, volumeName), rootDir...),
		append(macCatalogKey(2, ""), thread...),
		append(macCatalogKey(2, "System"), system...),
	} {
		be.PutUint16(leaf[510-2*i:], uint16(offset))
		offset += copy(leaf[offset:], record)
	}
	be.PutUint16(leaf[504:], uint16(offset))

	return image, nil
}

// macSystemResources returns the resource fork of the System file. See Inside
// Macintosh volume I, chapter 5 "The Resource Manager", section "Format of a
// Resource File".
func macSystemResources() []byte {
	const text = "Hello from the TinyGo System file!"
	resources := []struct {
		kind string
		id   uint16
		data []byte
	}{
		{"STR ", 128, append([]byte{byte(len(text))}, text...)},
		// The Window Manager draws the desktop with this pattern.
		{"PAT ", 16, []byte{0xaa, 0x55, 0xaa, 0x55, 0xaa, 0x55, 0xaa, 0x55}},
	}
	const dataStart = 256
	be := binary.BigEndian

	// Each type has one resource without a name.
	var data, types, refs []byte
	types = be.AppendUint16(types, uint16(len(resources)-1))
	for i, r := range resources {
		types = append(types, r.kind...)
		types = be.AppendUint16(types, 0) // number of resources minus one
		types = be.AppendUint16(types, uint16(2+8*len(resources)+12*i))
		refs = be.AppendUint16(refs, r.id)
		refs = be.AppendUint16(refs, 0xffff)
		refs = be.AppendUint32(refs, uint32(len(data)))
		refs = be.AppendUint32(refs, 0) // handle
		data = be.AppendUint32(data, uint32(len(r.data)))
		data = append(data, r.data...)
		if len(data)%2 != 0 {
			data = append(data, 0)
		}
	}

	resMap := make([]byte, 28)
	resMap = append(resMap, types...)
	resMap = append(resMap, refs...)
	header := be.AppendUint32(nil, dataStart)
	header = be.AppendUint32(header, uint32(dataStart+len(data)))
	header = be.AppendUint32(header, uint32(len(data)))
	header = be.AppendUint32(header, uint32(len(resMap)))
	copy(resMap, header)
	be.PutUint16(resMap[24:], 28)                  // offset of the type list
	be.PutUint16(resMap[26:], uint16(len(resMap))) // offset of the name list

	fork := make([]byte, dataStart, macSectorSize)
	copy(fork, header)
	fork = append(fork, data...)
	return append(fork, resMap...)
}

// macTreeHeader writes the header node of a B-tree with one leaf node if there
// are records, or no other nodes if there are none.
func macTreeHeader(node []byte, maxKeyLen uint16, records uint32) {
	be := binary.BigEndian
	node[8] = 1                // ndType, header node
	be.PutUint16(node[10:], 3) // ndNRecs
	used := uint32(1)
	if records != 0 {
		used = 2
		be.PutUint16(node[14:], 1)       // bthDepth
		be.PutUint32(node[16:], 1)       // bthRoot
		be.PutUint32(node[20:], records) // bthNRecs
		be.PutUint32(node[24:], 1)       // bthFNode
		be.PutUint32(node[28:], 1)       // bthLNode
	}
	be.PutUint16(node[32:], macSectorSize)     // bthNodeSize
	be.PutUint16(node[34:], maxKeyLen)         // bthKeyLen
	be.PutUint32(node[36:], macTreeNodes)      // bthNNodes
	be.PutUint32(node[40:], macTreeNodes-used) // bthFree
	node[248] = 0xff << (8 - used)             // node bitmap
	be.PutUint16(node[510:], 14)
	be.PutUint16(node[508:], 120)
	be.PutUint16(node[506:], 248)
	be.PutUint16(node[504:], 504)
}

// macCatalogKey returns a catalog key, padded to an even length.
func macCatalogKey(parent uint32, name string) []byte {
	key := []byte{byte(6 + len(name)), 0}
	key = binary.BigEndian.AppendUint32(key, parent)
	key = append(key, byte(len(name)))
	key = append(key, name...)
	if len(key)%2 != 0 {
		key = append(key, 0)
	}
	return key
}
