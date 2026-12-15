package main

import (
	_ "embed"
	"encoding/binary"
)

// iconFile is the app icon. The installer uses the same file for the
// shortcuts; the app uses it for its window and taskbar button.
//
//go:embed assets/icon.ico
var iconFile []byte

// iconImage returns the image from an .ico file that fits a size in pixels
// best: the smallest one that is at least that large, or else the largest.
func iconImage(ico []byte, size int) []byte {
	if len(ico) < 6 {
		return nil
	}
	count := int(binary.LittleEndian.Uint16(ico[4:]))
	var best []byte
	bestSize := 0
	for i := 0; i < count; i++ {
		entry := 6 + 16*i
		if entry+16 > len(ico) {
			break
		}
		width := int(ico[entry])
		if width == 0 {
			width = 256
		}
		length := int(binary.LittleEndian.Uint32(ico[entry+8:]))
		offset := int(binary.LittleEndian.Uint32(ico[entry+12:]))
		if length <= 0 || offset < 0 || offset+length > len(ico) {
			continue
		}
		switch {
		case bestSize == 0,
			bestSize < size && width > bestSize,
			width >= size && width < bestSize:
			best, bestSize = ico[offset:offset+length], width
		}
	}
	return best
}
