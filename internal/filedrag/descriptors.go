package filedrag

import (
	"encoding/binary"
	"fmt"
	"io/fs"
	"strings"
	"unicode/utf16"
)

// windowsDescriptors encodes FILEGROUPDESCRIPTORW without depending on
// Go's struct layout. Explorer uses the order as the FileContents index.
func windowsDescriptors(entries []Entry) ([]byte, error) {
	const (
		descriptorSize = 592
		nameOffset     = 72
		fileAttrib     = 0x04
		fileSize       = 0x40
		fileUnicode    = 0x80000000
	)
	b := make([]byte, 4+len(entries)*descriptorSize)
	binary.LittleEndian.PutUint32(b, uint32(len(entries)))
	for i, e := range entries {
		if !fs.ValidPath(e.Name) || e.Name == "." || strings.ContainsAny(e.Name, "\\:*?\"<>|\x00") {
			return nil, fmt.Errorf("invalid file name for Explorer: %q", e.Name)
		}
		name := utf16.Encode([]rune(strings.ReplaceAll(e.Name, "/", "\\")))
		if len(name) >= 260 {
			return nil, fmt.Errorf("file path is too long for Explorer: %q", e.Name)
		}
		record := b[4+i*descriptorSize:]
		flags, attributes := uint32(fileUnicode|fileAttrib), uint32(0x80) // FILE_ATTRIBUTE_NORMAL
		if e.Directory {
			attributes = 0x10 // FILE_ATTRIBUTE_DIRECTORY
		} else if e.Size >= 0 {
			flags |= fileSize
			binary.LittleEndian.PutUint32(record[64:], uint32(e.Size>>32))
			binary.LittleEndian.PutUint32(record[68:], uint32(e.Size))
		}
		binary.LittleEndian.PutUint32(record, flags)
		binary.LittleEndian.PutUint32(record[36:], attributes)
		for n, c := range name {
			binary.LittleEndian.PutUint16(record[nameOffset+2*n:], c)
		}
	}
	return b, nil
}
