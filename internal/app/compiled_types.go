package app

import "strings"

type extensionMatcher struct {
	all   bool
	types map[string]struct{}
}

func compileExtensionMatcher(types typeFilter, emptyAll bool) extensionMatcher {
	matcher := extensionMatcher{all: emptyAll && len(types) == 0}
	for _, kind := range types {
		if kind == "*" {
			matcher.all = true
			return matcher
		}
		if matcher.types == nil {
			matcher.types = map[string]struct{}{}
		}
		matcher.types[kind] = struct{}{}
	}
	return matcher
}
func (matcher extensionMatcher) matches(lowerName string) bool {
	if matcher.all {
		return true
	}
	if len(matcher.types) == 0 {
		return false
	}
	for offset := strings.IndexByte(lowerName, '.'); offset >= 0; {
		if _, ok := matcher.types[lowerName[offset+1:]]; ok {
			return true
		}
		next := strings.IndexByte(lowerName[offset+1:], '.')
		if next < 0 {
			break
		}
		offset += next + 1
	}
	return false
}
