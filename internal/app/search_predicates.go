package app

import (
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type searchPrefix struct {
	pattern bool
	compile func(string) (searchMatcher, error)
}

// Prefix discovery and compilation share this registry. New metadata predicates
// can be added without changing the expression grammar or input handling.
var searchPrefixes = map[string]searchPrefix{
	"rule":     {},
	"label":    {compile: compileSearchLabel},
	"lable":    {compile: compileSearchLabel},
	"match":    {pattern: true, compile: findGlobCompiler(false, false)},
	"imath":    {pattern: true, compile: findGlobCompiler(false, true)},
	"ipath":    {pattern: true, compile: findGlobCompiler(false, true)},
	"path":     {pattern: true, compile: findGlobCompiler(false, false)},
	"iname":    {pattern: true, compile: findGlobCompiler(true, true)},
	"name":     {pattern: true, compile: findGlobCompiler(true, false)},
	"re":       {pattern: true, compile: compileSearchRegexp},
	"regex":    {pattern: true, compile: compileFindRegexp},
	"size":     {compile: compileSearchSize},
	"type":     {compile: compileSearchType},
	"maxdepth": {compile: searchDepthCompiler(false)},
	"mindepth": {compile: searchDepthCompiler(true)},
	"mtime":    {compile: searchTimeCompiler('m', false)},
	"mmin":     {compile: searchTimeCompiler('m', true)},
	"atime":    {compile: searchTimeCompiler('a', false)},
	"amin":     {compile: searchTimeCompiler('a', true)},
	"ctime":    {compile: searchTimeCompiler('c', false)},
	"cmin":     {compile: searchTimeCompiler('c', true)},
	"btime":    {compile: searchTimeCompiler('b', false)},
	"bmin":     {compile: searchTimeCompiler('b', true)},
}

func searchDepthCompiler(minimum bool) func(string) (searchMatcher, error) {
	return func(value string) (searchMatcher, error) {
		depth, err := strconv.ParseUint(value, 10, 31)
		if err != nil || strings.HasPrefix(value, "+") {
			return nil, fmt.Errorf("%s", tr("扫描深度需要非负整数"))
		}
		return func(entry searchEntry) bool {
			if entry.depth < 0 {
				return false
			}
			if minimum {
				return uint64(entry.depth) >= depth
			}
			return uint64(entry.depth) <= depth
		}, nil
	}
}

func searchGlobCompiler(filename, insensitive bool) func(string) (searchMatcher, error) {
	return func(value string) (searchMatcher, error) {
		pattern, err := compileListGlobCase(value, insensitive)
		if err != nil {
			return nil, err
		}
		return func(entry searchEntry) bool {
			candidate := entry.full
			if filename {
				candidate = entry.file.name
				if candidate == "" {
					candidate = filepath.Base(entry.full)
				}
			}
			return pattern.MatchString(candidate)
		}, nil
	}
}

func findGlobCompiler(filename, insensitive bool) func(string) (searchMatcher, error) {
	return func(value string) (searchMatcher, error) {
		return compileFindGlob(value, filename, insensitive)
	}
}

func compileSearchRegexp(value string) (searchMatcher, error) {
	pattern, err := regexp.Compile("(?i)" + value)
	if err != nil {
		return nil, err
	}
	return func(entry searchEntry) bool { return pattern.MatchString(entry.full) }, nil
}

type searchNumber struct {
	comparison byte
	value      int64
}

func parseSearchNumber(value string) (searchNumber, string, error) {
	var result searchNumber
	if value != "" && (value[0] == '+' || value[0] == '-') {
		result.comparison, value = value[0], value[1:]
	}
	index := 0
	for index < len(value) && value[index] >= '0' && value[index] <= '9' {
		index++
	}
	if index == 0 {
		return result, "", fmt.Errorf("%s", tr("需要非负整数，可加 +（大于）或 -（小于）"))
	}
	number, err := strconv.ParseInt(value[:index], 10, 64)
	if err != nil {
		return result, "", fmt.Errorf("%s", tr("数值过大"))
	}
	result.value = number
	return result, value[index:], nil
}

func (number searchNumber) matches(value int64) bool {
	switch number.comparison {
	case '+':
		return value > number.value
	case '-':
		return value < number.value
	default:
		return value == number.value
	}
}

func compileSearchSize(value string) (searchMatcher, error) {
	number, suffix, err := parseSearchNumber(value)
	if err != nil {
		return nil, err
	}
	// BSD find rounds default 512-byte blocks; explicit k/M/G/... units
	// compare exact byte sizes instead of rounding to the requested unit.
	if suffix == "" || suffix == "b" {
		return func(entry searchEntry) bool {
			size := entry.file.size
			if size < 0 {
				return false
			}
			blocks := size / 512
			if size%512 != 0 {
				blocks++
			}
			return number.matches(blocks)
		}, nil
	}
	var scale int64
	switch suffix {
	case "c", "B":
		scale = 1
	case "k", "K":
		scale = 1 << 10
	case "m", "M":
		scale = 1 << 20
	case "g", "G":
		scale = 1 << 30
	case "t", "T":
		scale = 1 << 40
	case "p", "P":
		scale = 1 << 50
	default:
		return nil, fmt.Errorf("%s", tr("大小单位支持 c/B（字节）、b（512 字节块）、k/K、M、G、T、P，例如 +1G"))
	}
	if number.value > math.MaxInt64/scale {
		return nil, fmt.Errorf("%s", tr("大小超出支持范围"))
	}
	number.value *= scale
	return func(entry searchEntry) bool {
		return entry.file.size >= 0 && number.matches(entry.file.size)
	}, nil
}

func compileSearchType(value string) (searchMatcher, error) {
	switch value {
	case "f":
		return func(entry searchEntry) bool { return !entry.file.isDirectory() }, nil
	case "d":
		return func(entry searchEntry) bool { return entry.file.isDirectory() }, nil
	default:
		return nil, fmt.Errorf("%s", tr("类型只支持 f（普通文件）或 d（目录）"))
	}
}

func searchTimeCompiler(field byte, minutes bool) func(string) (searchMatcher, error) {
	return func(value string) (searchMatcher, error) {
		if !supportsSearchTime(field) {
			return nil, fmt.Errorf("%s", tr("当前平台不支持此文件时间"))
		}
		number, suffix, err := parseSearchNumber(value)
		if err != nil {
			return nil, err
		}
		if minutes && suffix != "" {
			return nil, fmt.Errorf("%s", tr("min 前缀以分钟为单位，示例 -30；时间单位请用 time 前缀"))
		}
		if suffix != "" {
			seconds, err := parseSearchDuration(value)
			if err != nil {
				return nil, err
			}
			number.value = seconds
		}
		if minutes && number.value > (math.MaxInt64-59)/60 {
			return nil, fmt.Errorf("%s", tr("分钟数超出支持范围"))
		}
		return func(entry searchEntry) bool {
			stamp := searchTimestamp(entry.file, field)
			if stamp.IsZero() {
				return false
			}
			// Match macOS find's second precision and rounding. Bare *time
			// uses whole days, *min uses minute buckets, explicit units use
			// elapsed seconds. Keep one reference clock for the whole list.
			seconds := entry.now.Unix() - stamp.Unix()
			if suffix != "" {
				return number.matches(seconds)
			}
			if !minutes {
				return number.matches(seconds / (24 * 60 * 60))
			}
			switch number.comparison {
			case '+':
				return seconds > number.value*60
			case '-':
				return seconds <= number.value*60
			default:
				return (seconds+59)/60 == number.value
			}
		}, nil
	}
}

// Compound units follow BSD find: 1h30m means 5400 seconds. Integer arithmetic
// also permits time spans beyond time.Duration's approximately 292-year range.
func parseSearchDuration(value string) (int64, error) {
	value = strings.TrimPrefix(strings.TrimPrefix(value, "+"), "-")
	var seconds int64
	for value != "" {
		number, suffix, err := parseSearchNumber(value)
		if err != nil || number.comparison != 0 || suffix == "" {
			return 0, fmt.Errorf("%s", tr("时间单位支持 s、m、h、d、w，例如 +7d 或 -1h30m"))
		}
		var scale int64
		switch suffix[0] {
		case 's':
			scale = 1
		case 'm':
			scale = 60
		case 'h':
			scale = 60 * 60
		case 'd':
			scale = 24 * 60 * 60
		case 'w':
			scale = 7 * 24 * 60 * 60
		default:
			return 0, fmt.Errorf("%s", tr("时间单位支持 s、m、h、d、w，例如 +7d 或 -1h30m"))
		}
		if number.value > (math.MaxInt64-seconds)/scale {
			return 0, fmt.Errorf("%s", tr("时间跨度超出支持范围"))
		}
		seconds += number.value * scale
		value = suffix[1:]
	}
	return seconds, nil
}

type searchTimes struct{ access, change, birth time.Time }

func searchTimestamp(entry fileEntry, field byte) time.Time {
	if field == 'm' {
		if entry.info != nil {
			return entry.info.ModTime()
		}
		return entry.modified
	}
	times := searchFileTimes(entry.info)
	switch field {
	case 'a':
		return times.access
	case 'c':
		return times.change
	default:
		return times.birth
	}
}
