package newfile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// On Windows, os.Open lets nobody delete the file while it is open, and a
// rename onto a name is a delete of what was there, so each read of a file
// held up its replacing, and enough reads one after another held it up for
// as long as Again tries. So kakel opens its own files letting them be
// deleted, and replaces one with POSIX semantics where the system has them:
// the name is the new file at once, and a read already going on reads the
// old one to its end, whole. A file some other program has open without
// letting it be deleted still holds the rename up, for Again to try again.

// readOpen is os.ReadFile, with the file open in a way that lets it be
// replaced meanwhile (openShared).
func readOpen(path string) ([]byte, error) {
	f, err := openShared(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, &os.PathError{Op: "read", Path: path, Err: err}
	}
	return b, nil
}

// openShared is os.Open, letting the file be deleted, and so replaced,
// while it is open.
func openShared(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// fileRenameInfo is FILE_RENAME_INFO, with Flags in the place of its union
// with ReplaceIfExists.
type fileRenameInfo struct {
	Flags          uint32
	RootDirectory  windows.Handle
	FileNameLength uint32
	FileName       [windows.MAX_LONG_PATH]uint16
}

// renameOver is os.Rename, replacing what is at to with POSIX semantics:
// done even while to is open, by whoever let it be deleted. A system
// without them, before Windows 10 1809 or on FAT, has os.Rename itself.
func renameOver(from, to string) error {
	err := renamePOSIX(from, to)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) ||
		errors.Is(err, windows.ERROR_INVALID_FUNCTION) {
		return os.Rename(from, to)
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// renamePOSIX renames from to to by FileRenameInfoEx, replacing what is
// there.
func renamePOSIX(from, to string) error {
	abs, err := filepath.Abs(to)
	if err != nil {
		return err
	}
	dest, err := windows.UTF16FromString(abs)
	if err != nil {
		return err
	}
	info := new(fileRenameInfo)
	if len(dest) > len(info.FileName) {
		return windows.ERROR_FILENAME_EXCED_RANGE
	}
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(src, windows.DELETE|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	info.Flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.FileNameLength = uint32((len(dest) - 1) * 2)
	copy(info.FileName[:], dest)
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfoEx,
		(*byte)(unsafe.Pointer(info)), uint32(unsafe.Sizeof(*info)))
}
