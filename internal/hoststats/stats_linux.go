package hoststats

import (
	"bytes"
	"errors"
	"os"
	"strconv"
)

func readCounters() (counters, error) {
	cpu, err := os.ReadFile("/proc/stat")
	if err != nil {
		return counters{}, err
	}
	memory, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return counters{}, err
	}
	return linuxCounters(cpu, memory)
}

func linuxCounters(cpu, memory []byte) (counters, error) {
	var result counters
	first, _, _ := bytes.Cut(cpu, []byte("\n"))
	fields := bytes.Fields(first)
	if len(fields) < 9 || string(fields[0]) != "cpu" {
		return result, errors.New("invalid aggregate CPU counters")
	}
	// Guest ticks are already included in user and nice.
	for i, field := range fields[1:9] {
		ticks, err := strconv.ParseUint(string(field), 10, 64)
		if err != nil {
			return result, err
		}
		if i == 3 || i == 4 {
			result.idle += ticks
		} else {
			result.busy += ticks
		}
	}
	var available uint64
	foundAvailable := false
	for line := range bytes.SplitSeq(memory, []byte("\n")) {
		fields := bytes.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch string(fields[0]) {
		case "MemTotal:", "MemAvailable:":
			kib, err := strconv.ParseUint(string(fields[1]), 10, 64)
			if err != nil {
				return result, err
			}
			if string(fields[0]) == "MemTotal:" {
				result.memoryTotal = kib * 1024
			} else {
				available = kib * 1024
				foundAvailable = true
			}
		}
	}
	if result.memoryTotal == 0 || !foundAvailable {
		return result, errors.New("missing physical memory counters")
	}
	result.memoryUsed = result.memoryTotal - min(available, result.memoryTotal)
	return result, nil
}
