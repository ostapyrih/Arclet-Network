package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"runtime"
	"strings"
)

// machineMeter reads the load of the whole machine from Linux; elsewhere the
// numbers stay zero.
type machineMeter struct{ busy, total uint64 }

func (m *machineMeter) read() nodeLoad {
	load := nodeLoad{Cores: runtime.NumCPU()}
	if data, err := os.ReadFile("/proc/stat"); err == nil {
		load.CPU = m.cpu(data)
	}
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		load.Memory, load.MemoryTotal = machineMemory(data)
	}
	return load
}

func (m *machineMeter) cpu(stat []byte) float64 {
	line, _, _ := bytes.Cut(stat, []byte("\n"))
	fields := strings.Fields(string(line))
	if len(fields) < 9 || fields[0] != "cpu" {
		return 0
	}
	var total, idle uint64
	for i, text := range fields[1:9] { // guest time is already part of user time
		var n uint64
		fmt.Sscan(text, &n)
		total += n
		if i == 3 || i == 4 { // idle and waiting for a disk
			idle += n
		}
	}
	busy := total - idle
	before := *m
	*m = machineMeter{busy, total}
	if before.total == 0 || total <= before.total || busy < before.busy {
		return 0
	}
	return float64(busy-before.busy) / float64(total-before.total)
}

func machineMemory(info []byte) (used, total int64) {
	var available int64
	for lines := bufio.NewScanner(bytes.NewReader(info)); lines.Scan(); {
		var kb int64
		if _, err := fmt.Sscanf(lines.Text(), "MemTotal: %d kB", &kb); err == nil {
			total = kb << 10
		} else if _, err := fmt.Sscanf(lines.Text(), "MemAvailable: %d kB", &kb); err == nil {
			available = kb << 10
		}
	}
	return total - available, total
}
