package app

import (
	"fmt"
	"math"
	"runtime/debug"
	"strconv"
	"strings"
)

func parseMemoryBudget(value string) (int64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	if strings.EqualFold(value, "off") {
		return math.MaxInt64, nil
	}
	position := 0
	for position < len(value) && (value[position] >= '0' && value[position] <= '9' || value[position] == '.') {
		position++
	}
	number, err := strconv.ParseFloat(value[:position], 64)
	units := map[string]float64{"B": 1, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12, "KIB": 1 << 10, "MIB": 1 << 20, "GIB": 1 << 30, "TIB": 1 << 40}
	multiplier, valid := units[strings.ToUpper(strings.TrimSpace(value[position:]))]
	bytes := number * multiplier
	if err != nil || !valid || bytes < 16<<20 || bytes >= float64(math.MaxInt64) {
		return 0, fmt.Errorf(tr("无效内存预算 %q；至少 16MiB，例如 3GiB，off 取消限制"), value)
	}
	return int64(bytes), nil
}

// Leave both GOMEMLIMIT and GOGC alone unless the caller explicitly requests
// a different soft limit. This is a Go runtime budget, not an RSS cap.
func applyMemoryBudget(limit int64) func() {
	if limit == 0 {
		return func() {}
	}
	previous := debug.SetMemoryLimit(limit)
	return func() { debug.SetMemoryLimit(previous) }
}
