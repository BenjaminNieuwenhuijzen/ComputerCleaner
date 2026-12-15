//go:build !windows

package main

// runWindow is only implemented on Windows; elsewhere the UI opens in a
// browser tab.
func runWindow(string) bool { return false }
