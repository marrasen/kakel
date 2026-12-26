//go:build windows

package keyseal

import (
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

// protect seals b with DPAPI, for this user on this computer.
func protect(b []byte) ([]byte, error) {
	return dpapi(b, true)
}

// unprotect opens what protect sealed.
func unprotect(b []byte) ([]byte, error) {
	return dpapi(b, false)
}

func dpapi(b []byte, seal bool) ([]byte, error) {
	in := windows.DataBlob{Size: uint32(len(b))}
	if len(b) > 0 {
		in.Data = &b[0]
	}
	var out windows.DataBlob
	var err error
	if seal {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data))) }()
	return slices.Clone(unsafe.Slice(out.Data, out.Size)), nil
}

// Windows keeps no key in a keyring: DPAPI seals the secret itself.
func setKey(string, []byte) error   { return errNoStore }
func getKey(string) ([]byte, error) { return nil, errNoStore }
func forgetKey(string) error        { return nil }
