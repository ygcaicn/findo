package app

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestProcessUsageUsesIntervalCPUAndCurrentResidentMemory(t *testing.T) {
	start := time.Now()
	usage := processUsage{sample: processUsageSample{at: start, cpuTime: time.Second, cpuOK: true}}
	usage.update(processUsageSample{at: start.Add(2 * time.Second), cpuTime: 3500 * time.Millisecond, resident: 64 << 20, cpuOK: true, residentOK: true})
	if !usage.cpuReady || usage.cpuPercent != 125 || usage.label() != "CPU 125.0% · RSS 64.0 MiB" {
		t.Fatalf("unexpected process usage: %+v, %s", usage, usage.label())
	}
	// RSS can decrease; it must not display the process's historical peak.
	usage.update(processUsageSample{at: start.Add(4 * time.Second), cpuTime: 3500 * time.Millisecond, resident: 32 << 20, cpuOK: true, residentOK: true})
	if usage.cpuPercent != 0 || usage.label() != "CPU 0.0% · RSS 32.0 MiB" {
		t.Fatal(usage.label())
	}
	usage.update(processUsageSample{at: start.Add(6 * time.Second)})
	if usage.cpuReady || usage.label() != "CPU — · RSS —" {
		t.Fatal("unavailable samples must not reuse old values")
	}
}

func TestResourceUpdatesContinueWhileIdleAndWatchingDisabled(t *testing.T) {
	m := fixtureModel(t)
	previous := m.processUsage.sample
	sample := processUsageSample{at: previous.at.Add(processUsageInterval), cpuTime: previous.cpuTime, cpuOK: previous.cpuOK, resident: 32 << 20, residentOK: true}
	next, command := m.Update(sample)
	m = next.(model)
	if command == nil || m.scanning || m.opts.autoRefresh || m.processUsage.sample != sample {
		t.Fatal("resource sampling must reschedule independently of file scanning")
	}
}

func TestHeaderKeepsUsageAndRefreshStateInNarrowWindows(t *testing.T) {
	defer func() { _ = setLanguage("zh-CN") }()
	for _, lang := range []string{"zh-CN", "zh-TW", "en"} {
		_ = setLanguage(lang)
		m := fixtureModel(t)
		m.processUsage = processUsage{sample: processUsageSample{resident: 64 << 20, residentOK: true}, cpuReady: true, cpuPercent: 125}
		for _, width := range []int{minimumWidth, 80, 120} {
			m.width = width
			for _, enabled := range []bool{false, true} {
				m.opts.autoRefresh = enabled
				for _, paused := range []bool{false, true} {
					m.watchPaused = paused
					for _, help := range []bool{false, true} {
						m.help = help
						header := strings.Split(ansi.Strip(m.View()), "\n")[0]
						if !strings.Contains(header, m.autoRefreshLabel()) || !strings.Contains(header, "CPU 125.0%") || !strings.Contains(header, "RSS 64.0 MiB") || ansi.StringWidth(header) > width {
							t.Fatalf("%s width %d: %s", lang, width, header)
						}
					}
				}
			}
		}
	}
}
