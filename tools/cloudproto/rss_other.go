//go:build !darwin && !linux

package main

func processPeakRSSBytes() uint64 { return 0 }
