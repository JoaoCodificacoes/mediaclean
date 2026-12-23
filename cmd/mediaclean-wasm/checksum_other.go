//go:build !wasip1

package main

// useHostChecksum keeps hash/crc32 on builds that are not WebAssembly.
func useHostChecksum() {}

// useHostScan keeps the Go byte search on builds that are not WebAssembly.
func useHostScan() {}
