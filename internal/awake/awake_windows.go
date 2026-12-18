package awake

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32           = windows.NewLazySystemDLL("kernel32.dll")
	powerCreateRequest = kernel32.NewProc("PowerCreateRequest")
	powerSetRequest    = kernel32.NewProc("PowerSetRequest")
	powerClearRequest  = kernel32.NewProc("PowerClearRequest")
	getPowerStatus     = kernel32.NewProc("GetSystemPowerStatus")
)

// reasonContext is REASON_CONTEXT with a simple string: Windows shows
// the reason in powercfg /requests.
type reasonContext struct {
	version uint32
	flags   uint32
	reason  *uint16
	_       [16]byte // the rest of the union, for the detailed form
}

const (
	powerRequestContextSimpleString = 0x1
	powerRequestSystemRequired      = 1
)

// inhibit makes a power request that the system stay on, which Windows
// lets go of by itself when kakel ends. It is never lost before.
func inhibit(why string, _ func(error)) (func(), error) {
	text, err := windows.UTF16PtrFromString(why)
	if err != nil {
		return nil, err
	}
	rc := reasonContext{version: 0, flags: powerRequestContextSimpleString, reason: text}
	h, _, err := powerCreateRequest.Call(uintptr(unsafe.Pointer(&rc)))
	if windows.Handle(h) == windows.InvalidHandle || h == 0 {
		return nil, fmt.Errorf("PowerCreateRequest: %w", err)
	}
	if ok, _, err := powerSetRequest.Call(h, powerRequestSystemRequired); ok == 0 {
		_ = windows.CloseHandle(windows.Handle(h))
		return nil, fmt.Errorf("PowerSetRequest: %w", err)
	}
	return func() {
		_, _, _ = powerClearRequest.Call(h, powerRequestSystemRequired)
		_ = windows.CloseHandle(windows.Handle(h))
	}, nil
}

// systemPowerStatus is SYSTEM_POWER_STATUS.
type systemPowerStatus struct {
	acLineStatus        byte
	batteryFlag         byte
	batteryLifePercent  byte
	systemStatusFlag    byte
	batteryLifeTime     uint32
	batteryFullLifeTime uint32
}

// hasBattery reports whether the computer has a battery of its own.
func hasBattery() bool {
	var s systemPowerStatus
	if ok, _, _ := getPowerStatus.Call(uintptr(unsafe.Pointer(&s))); ok == 0 {
		return false
	}
	const noBattery, unknown = 128, 255
	return s.batteryFlag != unknown && s.batteryFlag&noBattery == 0
}

// onMains reports whether the computer has mains power, or no battery.
func onMains() (bool, error) {
	var s systemPowerStatus
	if ok, _, err := getPowerStatus.Call(uintptr(unsafe.Pointer(&s))); ok == 0 {
		return true, fmt.Errorf("GetSystemPowerStatus: %w", err)
	}
	const noBattery = 128
	return s.acLineStatus != 0 || s.batteryFlag&noBattery != 0, nil
}
