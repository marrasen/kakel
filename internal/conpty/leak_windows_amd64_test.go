//go:build windows && amd64

package conpty

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// openConsoles lists the process ids of the OpenConsoles this test binary
// started, from where kakel puts it. That place is the user's cache,
// shared with every other package's tests, which go test runs at the
// same time, and which open panes there of their own.
func openConsoles(t *testing.T) map[uint32]bool {
	t.Helper()
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(snap) }()
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	pids := map[uint32]bool{}
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ParentProcessID != uint32(os.Getpid()) || windows.UTF16ToString(e.ExeFile[:]) != "OpenConsole.exe" {
			continue
		}
		h, oerr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID)
		if oerr != nil {
			continue
		}
		buf := make([]uint16, windows.MAX_PATH)
		size := uint32(len(buf))
		if windows.QueryFullProcessImageName(h, 0, &buf[0], &size) == nil && samePath(windows.UTF16ToString(buf[:size]), filepath.Join(placed, "OpenConsole.exe")) {
			pids[e.ProcessID] = true
		}
		_ = windows.CloseHandle(h)
	}
	return pids
}

// newConsoles opens a console and returns it with the OpenConsoles that started with it.
func newConsoles(t *testing.T) (*Console, map[uint32]bool) {
	t.Helper()
	before := openConsoles(t)
	c, err := New(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	started := map[uint32]bool{}
	for pid := range openConsoles(t) {
		if !before[pid] {
			started[pid] = true
		}
	}
	if len(started) == 0 {
		_ = c.Close()
		t.Fatal("no OpenConsole started with the console")
	}
	return c, started
}

// waitGone fails the test unless the given OpenConsoles all exit within five seconds.
func waitGone(t *testing.T, pids map[uint32]bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		left := 0
		for pid := range openConsoles(t) {
			if pids[pid] {
				left++
			}
		}
		if left == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d OpenConsole running after the console was closed", left)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A console closed while its program runs, and the program then
// killed, as a pane closes, leaves no OpenConsole running.
func TestAConsoleClosedUnderItsProgramEndsItsHost(t *testing.T) {
	if chosen() == system {
		t.Skip("OpenConsole is not in use")
	}
	c, started := newConsoles(t)
	cmd := `C:\Windows\System32\ping.exe`
	p, err := c.Start(cmd, []string{cmd, "-n", "30", "127.0.0.1"}, "", os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, c) }()
	c.Release()
	_ = p.Kill()
	_, _ = p.Wait()
	_ = c.Close()
	waitGone(t, started)
}

// A console's OpenConsole is held in the job that kills it as kakel
// ends. Windows' own console host ends with the process that made it;
// an OpenConsole was seen to stay, with nothing in it, after a test
// binary ended with a pane open.
func TestAConsoleEndsWithKakel(t *testing.T) {
	if chosen() == system {
		t.Skip("OpenConsole is not in use")
	}
	c, err := New(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	job, err := hosts()
	if err != nil {
		t.Fatal(err)
	}
	handles := (*[3]windows.Handle)(*(*unsafe.Pointer)(unsafe.Pointer(&c.hpc)))
	var in int32
	isProcessInJob := windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")
	if r, _, err := isProcessInJob.Call(uintptr(handles[2]), uintptr(job), uintptr(unsafe.Pointer(&in))); r == 0 {
		t.Fatal(err)
	}
	if in == 0 {
		t.Fatal("the console's OpenConsole is not held to end with kakel")
	}
}

// A console closed with nothing ever started in it, as when the program
// cannot be found, leaves no OpenConsole running.
func TestAConsoleNeverUsedEndsItsHost(t *testing.T) {
	if chosen() == system {
		t.Skip("OpenConsole is not in use")
	}
	c, started := newConsoles(t)
	_ = c.Close()
	waitGone(t, started)
}
