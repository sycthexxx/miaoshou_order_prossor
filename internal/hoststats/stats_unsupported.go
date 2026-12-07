//go:build !linux && (!darwin || !cgo)

package hoststats

import "errors"

func readCounters() (counters, error) {
	return counters{}, errors.New("host counters unavailable on this build")
}
