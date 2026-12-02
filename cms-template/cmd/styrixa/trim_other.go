//go:build !linux

package main

// trimBinary ist nur unter Linux nötig (siehe trim_linux.go).
func trimBinary() {}
