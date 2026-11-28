package guest

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// zoneInternet is the Mark of the Web a browser gives what it downloads:
// zone 3 is the internet. Windows asks before it runs such a file, and
// Office opens one in Protected View.
const zoneInternet = "[ZoneTransfer]\r\nZoneId=3\r\n"

// markFromWeb gives f the Mark of the Web, in its Zone.Identifier stream.
// The stream is opened from f's own handle, and not by a path, which may
// name another file by now.
func markFromWeb(f *os.File) error {
	name, err := windows.NewNTUnicodeString(":Zone.Identifier")
	if err != nil {
		return err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(f.Fd()), ObjectName: name}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var h windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, windows.FILE_GENERIC_WRITE, &oa, &iosb, nil, windows.FILE_ATTRIBUTE_NORMAL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OVERWRITE_IF,
		windows.FILE_NON_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return err
	}
	stream := os.NewFile(uintptr(h), "Zone.Identifier")
	_, err = stream.WriteString(zoneInternet)
	if cerr := stream.Close(); err == nil {
		err = cerr
	}
	return err
}
