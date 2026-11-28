package app

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

func canonicalLabel(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	switch value {
	case "cleanup", "cleanable", "可清理", "可清理的", "可清理项", "可清理項", "清理", "🧹":
		return "cleanable"
	case "可重建":
		return "rebuildable"
	case "缓存", "緩存", "快取":
		return "cache"
	case "环境", "環境", "虚拟环境", "虛擬環境":
		return "environment"
	case "构建", "構建", "编译产物", "編譯產物":
		return "build"
	}
	return value
}
func appendLabel(labels []string, value string) []string {
	value = canonicalLabel(value)
	if value != "" && !containsString(labels, value) {
		return append(labels, value)
	}
	return labels
}
func compileSearchLabel(value string) (searchMatcher, error) {
	label := canonicalLabel(value)
	if label == "" {
		return nil, fmt.Errorf("%s", tr("标签不能为空"))
	}
	return func(entry searchEntry) bool { return containsString(entry.file.presentation.labels, label) }, nil
}
func queryUsesLabels(node *searchNode, catalog *ruleCatalog) bool {
	if node == nil {
		return false
	}
	if node.token.mode == "label" || node.token.mode == "lable" {
		return true
	}
	if node.token.mode == "rule" && catalog != nil && catalog.labelDependent[node.token.value] {
		return true
	}
	for _, child := range node.children {
		if queryUsesLabels(child, catalog) {
			return true
		}
	}
	return false
}

// Label-dependent rule predicates are evaluated again after classification.
// Classifier conditions cannot depend on labels, so this phase is acyclic.
func (annotations *ruleAnnotations) refreshLabels(file *fileEntry, now time.Time) {
	catalog := annotations.catalog
	if len(catalog.labelDependent) == 0 {
		return
	}
	keys := make([]string, 0, len(file.ruleKeys))
	for _, key := range file.ruleKeys {
		if strings.HasPrefix(key, "rule:") && catalog.labelDependent[strings.TrimPrefix(key, "rule:")] {
			continue
		}
		keys = append(keys, key)
	}
	file.ruleKeys = keys
	file.ruleKnown &^= catalog.labelMask
	file.ruleMatched &^= catalog.labelMask
	entry := searchEntry{full: file.path, folded: file.foldedPath, file: *file, now: now, ruleMemo: &ruleMemo{known: file.ruleKnown, matched: file.ruleMatched}}
	for name, nodes := range annotations.contexts {
		if !catalog.labelDependent[name] {
			continue
		}
		for _, node := range nodes {
			if node.matches(entry) {
				file.ruleKeys = append(file.ruleKeys, "rule:"+name)
				break
			}
		}
	}
	entry.file = *file
	rules := make([]string, 0, len(file.rules))
	for _, name := range file.rules {
		if !catalog.labelDependent[name] {
			rules = append(rules, name)
		}
	}
	for _, preset := range catalog.presets {
		if catalog.labelDependent[preset.ID] && catalog.matches(preset.ID, entry) {
			rules = append(rules, preset.ID)
		}
	}
	sort.Strings(rules)
	file.rules = rules
	file.ruleKnown, file.ruleMatched = entry.ruleMemo.known, entry.ruleMemo.matched
}

type labelSetKey struct {
	format    string
	directory bool
	matched   uint64
}

func (session *presentationSession) labelsFor(file fileEntry, format string, matched uint64) []string {
	key := labelSetKey{format: format, directory: file.isDirectory(), matched: matched}
	if labels, ok := session.labelSets[key]; ok {
		return labels
	}
	kind := "file"
	if key.directory {
		kind = "directory"
	}
	labels := appendLabel(nil, kind)
	if format != "" {
		labels = appendLabel(labels, format)
	}
	for index, classifier := range session.engine.classifiers {
		if matched&(uint64(1)<<uint(index)) == 0 {
			continue
		}
		for _, label := range classifier.labels {
			labels = appendLabel(labels, label)
		}
	}
	session.labelSets[key] = labels
	return labels
}
