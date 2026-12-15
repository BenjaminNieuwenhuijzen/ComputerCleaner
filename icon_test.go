package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestIconImagePicksBestSize(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n")
	for want, got := range map[int][]byte{
		16:  iconImage(iconFile, 16),
		24:  iconImage(iconFile, 22), // nothing at 22: take the next size up
		48:  iconImage(iconFile, 48),
		256: iconImage(iconFile, 128),
	} {
		if len(got) == 0 {
			t.Fatalf("no image for %d px", want)
		}
		if want == 256 {
			if !bytes.HasPrefix(got, png) {
				t.Errorf("the 256 px image is not a PNG")
			}
			continue
		}
		// Bitmap images start with a header that holds their width.
		if w := int(binary.LittleEndian.Uint32(got[4:])); w != want {
			t.Errorf("got a %d px image, want %d px", w, want)
		}
	}
	if !bytes.HasPrefix(iconImage(iconFile, 1000), png) {
		t.Error("a request beyond the largest size should return the largest image")
	}
	if iconImage(nil, 32) != nil || iconImage([]byte{0, 0, 1, 0, 9, 0}, 32) != nil {
		t.Error("a damaged icon file should give no image")
	}
}
