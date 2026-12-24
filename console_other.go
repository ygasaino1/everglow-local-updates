//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
)

// Non-Windows stubs, for development and testing only.
func stty(a ...string) error {
	c := exec.Command("stty", a...)
	c.Stdin = os.Stdin
	return c.Run()
}

func initConsole() (func(), error) {
	if err := stty("raw", "-echo"); err != nil {
		return nil, err
	}
	return func() { stty("sane") }, nil
}

func termSize() (int, int)           { return 80, 25 }
func keepAwake() func()              { return func() {} }
func freeSpace(string) (int64, bool) { return 0, false }
func gameRunning() bool              { return false }
func relaunch(string) error          { return errors.New("restart needs Windows") }
func drives() []string               { return []string{"/"} }
