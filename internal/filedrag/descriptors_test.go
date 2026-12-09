package filedrag

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestWindowsFileGroupDescriptors(t *testing.T) {
	b, err := windowsDescriptors([]Entry{
		{Name: "source", Directory: true},
		{Name: "source/report-中文.txt", Size: 1<<33 + 5},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 4+2*592 || binary.LittleEndian.Uint32(b) != 2 {
		t.Fatalf("FILEGROUPDESCRIPTORW size %d, count %d", len(b), binary.LittleEndian.Uint32(b))
	}
	dir, file := b[4:4+592], b[4+592:]
	if binary.LittleEndian.Uint32(dir[36:]) != 0x10 || binary.LittleEndian.Uint32(file[36:]) != 0x80 {
		t.Fatal("missing directory or regular file attributes")
	}
	if binary.LittleEndian.Uint32(file[64:]) != 2 || binary.LittleEndian.Uint32(file[68:]) != 5 {
		t.Fatal("file size did not survive encoding")
	}
	var want bytes.Buffer
	for _, char := range utf16.Encode([]rune(`source\report-中文.txt`)) {
		binary.Write(&want, binary.LittleEndian, char)
	}
	if !bytes.HasPrefix(file[72:], append(want.Bytes(), 0, 0)) {
		t.Fatal("file name was not a terminated UTF-16 Windows path")
	}
	for _, name := range []string{"foo/../bar", "C:/bad", strings.Repeat("x", 260)} {
		if _, err := windowsDescriptors([]Entry{{Name: name}}); err == nil {
			t.Fatalf("accepted an invalid Explorer path %q", name)
		}
	}
}
