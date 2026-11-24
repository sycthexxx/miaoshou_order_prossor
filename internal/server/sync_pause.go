package server

import "time"

// Both logistics schedulers interpret daily windows in Beijing time.
type syncPause struct {
	PauseStart string `json:"pauseStart,omitempty"`
	PauseEnd   string `json:"pauseEnd,omitempty"`
}

func (p syncPause) valid() bool {
	if p.PauseStart == "" && p.PauseEnd == "" {
		return true
	}
	start, startErr := time.Parse("15:04", p.PauseStart)
	end, endErr := time.Parse("15:04", p.PauseEnd)
	return startErr == nil && endErr == nil && start.Format("15:04") == p.PauseStart &&
		end.Format("15:04") == p.PauseEnd && !start.Equal(end)
}

var logisticsTimeZone = time.FixedZone("UTC+8", 8*60*60)

func (p syncPause) pausedAt(now time.Time) bool {
	if p.PauseStart == "" {
		return false
	}
	clock := now.In(logisticsTimeZone).Format("15:04")
	if p.PauseStart < p.PauseEnd {
		return clock >= p.PauseStart && clock < p.PauseEnd
	}
	return clock >= p.PauseStart || clock < p.PauseEnd
}
