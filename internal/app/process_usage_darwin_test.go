//go:build darwin && cgo

package app

import "testing"

func TestNativeProcessUsageReadsCurrentProcess(t *testing.T) {
	first, second := readProcessUsage(), readProcessUsage()
	if !first.cpuOK || !first.residentOK || first.resident <= 0 || !second.cpuOK || second.cpuTime < first.cpuTime || second.at.Before(first.at) {
		t.Fatalf("invalid native samples: first=%+v second=%+v", first, second)
	}
}
