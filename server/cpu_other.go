//go:build !linux

package main

import "time"

func threadCPU() time.Duration { return -1 }
