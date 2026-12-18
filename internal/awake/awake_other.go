//go:build !linux && !darwin && !windows

package awake

func inhibit(string, func(error)) (func(), error) { return nil, ErrUnsupported }

func onMains() (bool, error) { return true, nil }

func hasBattery() bool { return false }
