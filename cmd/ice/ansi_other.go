//go:build !windows

package main

func enableANSI() func() { return func() {} }
