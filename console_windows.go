package main

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

var (
	k32        = syscall.NewLazyDLL("kernel32.dll")
	setMode    = k32.NewProc("SetConsoleMode")
	bufInfo    = k32.NewProc("GetConsoleScreenBufferInfo")
	execState  = k32.NewProc("SetThreadExecutionState")
	diskFreeEx = k32.NewProc("GetDiskFreeSpaceExW")
	outputCP   = k32.NewProc("SetConsoleOutputCP")
)

func initConsole() (func(), error) {
	in, out := syscall.Handle(os.Stdin.Fd()), syscall.Handle(os.Stdout.Fd())
	var oldIn, oldOut uint32
	if err := syscall.GetConsoleMode(in, &oldIn); err != nil {
		return nil, err
	}
	if err := syscall.GetConsoleMode(out, &oldOut); err != nil {
		return nil, err
	}
	// VT input, no line buffering, echo or Ctrl+C processing.
	if r, _, err := setMode.Call(uintptr(in), uintptr(oldIn&^uint32(0x7)|0x200)); r == 0 {
		return nil, err
	}
	if r, _, err := setMode.Call(uintptr(out), uintptr(oldOut|0x1|0x4)); r == 0 {
		return nil, err
	}
	outputCP.Call(65001)
	return func() {
		setMode.Call(uintptr(in), uintptr(oldIn))
		setMode.Call(uintptr(out), uintptr(oldOut))
	}, nil
}

func termSize() (int, int) {
	var i struct {
		size, cursor             [2]int16
		attr                     uint16
		left, top, right, bottom int16
		max                      [2]int16
	}
	r, _, _ := bufInfo.Call(os.Stdout.Fd(), uintptr(unsafe.Pointer(&i)))
	if r == 0 {
		return 80, 25
	}
	return int(i.right-i.left) + 1, int(i.bottom-i.top) + 1
}

// keepAwake stops Windows from sleeping until the returned func is called.
func keepAwake() func() {
	execState.Call(0x80000001)
	return func() { execState.Call(0x80000000) }
}

func freeSpace(dir string) (int64, bool) {
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, false
	}
	var free uint64
	r, _, _ := diskFreeEx.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&free)), 0, 0)
	return int64(free), r != 0
}

func gameRunning() bool {
	out, err := exec.Command("tasklist", "/NH", "/FO", "CSV").Output()
	s := strings.ToLower(string(out))
	return err == nil && (strings.Contains(s, `"wow.exe"`) || strings.Contains(s, `"everglow launcher.exe"`))
}

// shares lists the disk shares that host exposes to the current user.
func shares(host string) ([]string, error) {
	out, err := exec.Command("net", "view", `\\`+host).CombinedOutput()
	if err != nil {
		return nil, err
	}
	var list []string
	table := false
	for _, l := range strings.Split(string(out), "\n") {
		l = strings.TrimRight(l, "\r ")
		if strings.HasPrefix(l, "---") {
			table = true
			continue
		}
		// Columns are separated by runs of spaces; "Disk" is the English type name.
		if i := strings.Index(l, "  "); table && i > 0 && strings.HasPrefix(strings.TrimLeft(l[i:], " "), "Disk") {
			list = append(list, l[:i])
		}
	}
	return list, nil
}

func drives() []string {
	var d []string
	for c := 'C'; c <= 'Z'; c++ {
		if _, err := os.Stat(string(c) + `:\`); err == nil {
			d = append(d, string(c)+`:\`)
		}
	}
	return d
}
