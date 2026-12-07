package hoststats

type Snapshot struct {
	CPUPercent    *float64 `json:"cpuPercent"`
	MemoryPercent float64  `json:"memoryPercent"`
	MemoryTotal   uint64   `json:"memoryTotal"`
}

type counters struct {
	busy, idle              uint64
	memoryUsed, memoryTotal uint64
}

type Sampler struct {
	previous counters
}

func (s *Sampler) Sample() *Snapshot {
	now, err := readCounters()
	if err != nil || now.memoryTotal == 0 {
		return nil
	}
	last := s.previous
	s.previous = now
	snapshot := &Snapshot{
		MemoryPercent: 100 * float64(min(now.memoryUsed, now.memoryTotal)) / float64(now.memoryTotal),
		MemoryTotal:   now.memoryTotal,
	}
	if last.memoryTotal != 0 && now.busy >= last.busy && now.idle >= last.idle {
		busy := now.busy - last.busy
		total := busy + now.idle - last.idle
		if total != 0 {
			value := 100 * float64(busy) / float64(total)
			snapshot.CPUPercent = &value
		}
	}
	return snapshot
}
