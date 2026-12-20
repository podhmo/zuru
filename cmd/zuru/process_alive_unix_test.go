//go:build unix

package main

import (
	"errors"
	"syscall"
)

func processAlive(pid int) (alive bool, supported bool) {
	err := syscall.Kill(pid, 0)
	if err == nil || errors.Is(err, syscall.EPERM) {
		return true, true
	}
	return false, true
}
