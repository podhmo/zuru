//go:build !unix

package main

func processAlive(int) (alive bool, supported bool) {
	return false, false
}
