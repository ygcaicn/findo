//go:build (!darwin && !linux) || !cgo

package app

import "fmt"

func compileFindRegexp(string) (searchMatcher, error) {
	return nil, fmt.Errorf("%s", tr("regex: 需要带 cgo 的 macOS 或 Linux 构建"))
}

func compileFindGlob(value string, filename, insensitive bool) (searchMatcher, error) {
	match, err := searchGlobCompiler(filename, insensitive)(value)
	if err != nil {
		return nil, err
	}
	return func(entry searchEntry) bool {
		if !filename && entry.findPath != "" {
			entry.full = entry.findPath
		}
		return match(entry)
	}, nil
}
