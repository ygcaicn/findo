package app

import (
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const processUsageInterval = 2 * time.Second

type processUsageSample struct {
	at         time.Time
	cpuTime    time.Duration
	resident   int64
	cpuOK      bool
	residentOK bool
}

type processUsage struct {
	sample     processUsageSample
	cpuPercent float64
	cpuReady   bool
}

func readProcessUsage() processUsageSample {
	sample := platformProcessUsage()
	sample.at = time.Now()
	return sample
}

func processUsageCommand() tea.Cmd {
	return tea.Tick(processUsageInterval, func(time.Time) tea.Msg { return readProcessUsage() })
}

func (usage *processUsage) update(sample processUsageSample) {
	previous := usage.sample
	usage.cpuReady = sample.cpuOK && previous.cpuOK && sample.at.After(previous.at) && sample.cpuTime >= previous.cpuTime
	if usage.cpuReady {
		// As in top, one fully occupied CPU core is 100%.
		usage.cpuPercent = 100 * float64(sample.cpuTime-previous.cpuTime) / float64(sample.at.Sub(previous.at))
	}
	usage.sample = sample
}

func (usage processUsage) label() string {
	cpu, memory := "—", "—"
	if usage.cpuReady {
		cpu = fmt.Sprintf("%.1f%%", usage.cpuPercent)
	}
	if usage.sample.residentOK {
		memory = formatBytes(usage.sample.resident)
	}
	return "CPU " + cpu + " · RSS " + memory
}
