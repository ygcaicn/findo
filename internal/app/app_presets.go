package app

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

//go:embed app_presets.json
var builtinAppPresets []byte

type appPreset struct {
	Priority       *int                 `json:"priority,omitempty"`
	Category       string               `json:"category,omitempty"`
	Labels         *[]string            `json:"labels,omitempty"`
	Roots          *rootSpec            `json:"roots,omitempty"`
	Children       map[string]appPreset `json:"-"`
	Aggregate      *aggregateSpec       `json:"aggregate,omitempty"`
	Capture        *captureSpec         `json:"capture,omitempty"`
	Resolver       *resolverSpec        `json:"resolver,omitempty"`
	Display        displaySpec          `json:"display,omitempty"`
	Ref            string               `json:"ref,omitempty"`
	treeNode       *ruleTreeNode
	treeOwn        bool
	treeDefinition bool
	treeReference  string
	Hooks          ruleHooks `json:"hooks,omitempty"`
	hookOrigin     ruleHookOrigin
	Description    ruleDescription `json:"description,omitempty"`
	Namespace      string          `json:"-"`
	Sources        []sourceSpec    `json:"sources,omitempty"`
	Override       bool            `json:"override,omitempty"`
	Query          string          `json:"query,omitempty"`
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Rules          []appRule       `json:"-"`
	Aliases        []string        `json:"aliases,omitempty"`
}

// The legacy rules array and the recursive rules mapping share their public
// spelling. Keep strict decoding for both, including nested rule definitions.
func (preset *appPreset) UnmarshalJSON(data []byte) error {
	type plain appPreset
	var raw json.RawMessage
	value := struct {
		*plain
		Rules *json.RawMessage `json:"rules"`
	}{(*plain)(preset), &raw}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	switch raw[0] {
	case '[':
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		return decoder.Decode(&preset.Rules)
	case '{':
		return json.Unmarshal(raw, &preset.Children)
	default:
		return fmt.Errorf("rules must be a legacy array or a mapping of child rules")
	}
}

func (preset appPreset) MarshalJSON() ([]byte, error) {
	type plain appPreset
	var rules any
	if preset.Children != nil {
		rules = preset.Children
	} else if len(preset.Rules) > 0 {
		rules = preset.Rules
	}
	return json.Marshal(struct {
		*plain
		Rules any `json:"rules,omitempty"`
	}{(*plain)(&preset), rules})
}

type appRule struct {
	Name             string   `json:"name"`
	Paths            []string `json:"paths"`
	Include          []string `json:"include,omitempty"`
	Exclude          []string `json:"exclude,omitempty"`
	Scope            string   `json:"scope,omitempty"`
	Entry            string   `json:"entry,omitempty"`
	DirectoryNames   []string `json:"directory_names,omitempty"`
	DirectoryMarkers []string `json:"directory_markers,omitempty"`
	ExcludeAncestors []string `json:"exclude_ancestors,omitempty"`
	ProjectMarkers   []string `json:"project_markers,omitempty"`
	RequireMarkers   bool     `json:"require_markers,omitempty"`
	SkipDirs         []string `json:"skip_dirs,omitempty"`
	ProjectPlist     string   `json:"project_plist,omitempty"`
	ProjectKey       string   `json:"project_key,omitempty"`
	filter           fileFilter
}

func loadAppPresets(data []byte) ([]appPreset, error) {
	var presets []appPreset
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&presets); err != nil {
		return nil, fmt.Errorf(tr("无法读取应用预设：%w"), err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("%s", tr("应用预设必须是单个 JSON 数组"))
	}
	if len(presets) == 0 {
		return nil, fmt.Errorf("%s", tr("应用预设不能为空"))
	}
	seen := make(map[string]bool)
	for index := range presets {
		preset := &presets[index]
		if err := preset.Hooks.validate(); err != nil {
			return nil, fmt.Errorf("rule %s: %w", preset.ID, err)
		}
		if preset.recursive() {
			if !validPresetName(preset.ID) || seen[preset.ID] || strings.TrimSpace(preset.Name) == "" {
				return nil, fmt.Errorf("invalid recursive rule %q", preset.ID)
			}
			if err := validateRecursiveRule(*preset); err != nil {
				return nil, err
			}
			seen[preset.ID] = true
			for _, alias := range preset.Aliases {
				if !validPresetName(alias) || seen[alias] {
					return nil, fmt.Errorf("invalid or duplicate alias %q", alias)
				}
				seen[alias] = true
			}
			continue
		}
		forms := 0
		if len(preset.Rules) > 0 {
			forms++
		}
		if strings.TrimSpace(preset.Query) != "" {
			forms++
		}
		if len(preset.Sources) > 0 {
			forms++
		}
		if !validPresetName(preset.ID) || seen[preset.ID] || strings.TrimSpace(preset.Name) == "" || forms != 1 {
			return nil, fmt.Errorf(tr("无效规则 %q：query、sources、rules 需要且只能选择一种"), preset.ID)
		}
		for _, source := range preset.Sources {
			if source.Select.Files == "" && source.Select.Directories == "" {
				return nil, fmt.Errorf(tr("规则 %s 的 source 没有选择文件或目录"), preset.ID)
			}
		}

		seen[preset.ID] = true
		for _, alias := range preset.Aliases {
			if !validPresetName(alias) || seen[alias] {
				return nil, fmt.Errorf(tr("无效或重复的应用别名：%q"), alias)
			}
			seen[alias] = true
		}
		ruleNames := make(map[string]bool)
		for ruleIndex := range preset.Rules {
			rule := &preset.Rules[ruleIndex]
			if strings.TrimSpace(rule.Name) == "" || ruleNames[rule.Name] || len(rule.Paths) == 0 {
				return nil, fmt.Errorf(tr("应用 %s 的规则名必须唯一且路径不能为空"), preset.ID)
			}
			ruleNames[rule.Name] = true
			if err := validateDirectoryRule(*rule); err != nil {
				return nil, fmt.Errorf(tr("应用 %s 规则 %s：%w"), preset.ID, rule.Name, err)
			}
			for _, pattern := range rule.Paths {
				if strings.TrimSpace(pattern) == "" {
					return nil, fmt.Errorf(tr("应用 %s 的路径模式不能为空"), preset.ID)
				}
				if rule.Scope == "project" || rule.Scope == "roots" {
					clean := filepath.Clean(pattern)
					if filepath.IsAbs(pattern) || strings.HasPrefix(pattern, "~") || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
						return nil, fmt.Errorf(tr("应用 %s 的项目路径必须位于扫描起点内：%q"), preset.ID, pattern)
					}
				}
				if rule.Scope != "project" && rule.Scope != "roots" && !strings.HasPrefix(pattern, "~/") && !filepath.IsAbs(pattern) {
					return nil, fmt.Errorf(tr("应用 %s 的路径必须是绝对路径或以 ~/ 开头：%q"), preset.ID, pattern)
				}
				if _, err := filepath.Match(pattern, ""); err != nil {
					return nil, fmt.Errorf(tr("应用 %s 的路径模式无效：%w"), preset.ID, err)
				}
			}
			include, err := parseTypes(rule.Include)
			if err != nil {
				return nil, fmt.Errorf(tr("应用 %s 规则 %s：%w"), preset.ID, rule.Name, err)
			}
			exclude, err := parseTypes(rule.Exclude)
			if err != nil {
				return nil, fmt.Errorf(tr("应用 %s 规则 %s：%w"), preset.ID, rule.Name, err)
			}
			rule.filter = fileFilter{include: include, exclude: exclude}
		}
	}
	return presets, nil
}

func hasAppRule(names []string, presets []appPreset, scope, entry string) bool {
	for _, preset := range presets {
		for _, name := range names {
			if preset.ID != name {
				continue
			}
			for _, rule := range preset.Rules {
				if (scope == "" || rule.Scope == scope) && (entry == "" || rule.Entry == entry) {
					return true
				}
			}
		}
	}
	return false
}

func usesInputRoots(names []string, presets []appPreset) bool {
	return hasAppRule(names, presets, "project", "") || hasAppRule(names, presets, "roots", "")
}

func parseAppNames(values []string, presets []appPreset) ([]string, error) {
	available := make(map[string]string)
	for _, preset := range presets {
		available[preset.ID] = preset.ID
		for _, alias := range preset.Aliases {
			available[alias] = preset.ID
		}
	}
	var names []string
	seen := make(map[string]bool)
	for _, value := range values {
		for _, name := range strings.Split(value, ",") {
			name = strings.ToLower(strings.TrimSpace(name))
			if name == "" {
				return nil, fmt.Errorf("%s", tr("--rule 的规则名不能为空；findo rule list 查看内置规则"))
			}
			if available[name] == "" {
				return nil, fmt.Errorf(tr("未知规则 %q；findo rule list 查看内置规则"), name)
			}
			name = available[name]
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s", tr("--rule 需要至少一个规则名；findo rule list 查看内置规则"))
	}
	return names, nil
}

func resolveAppTargets(names []string, presets []appPreset, home string, ruleRoots ...scanTarget) ([]scanTarget, error) {
	if len(ruleRoots) == 0 {
		ruleRoots = []scanTarget{{root: ".", findRoot: "."}}
	}
	var targets []scanTarget
	for _, name := range names {
		var preset *appPreset
		for index := range presets {
			if presets[index].ID == name {
				preset = &presets[index]
				break
			}
		}
		if preset == nil {
			return nil, fmt.Errorf(tr("未知规则 %q；findo rule list 查看内置规则"), name)
		}
		for _, rule := range preset.Rules {
			seen := make(map[string]bool)
			type scopedPattern struct {
				pattern string
				base    scanTarget
			}
			var patterns []scopedPattern
			for _, pattern := range rule.Paths {
				if rule.Scope == "project" || rule.Scope == "roots" {
					for _, base := range ruleRoots {
						patterns = append(patterns, scopedPattern{filepath.Join(escapeGlobPath(base.root), pattern), base})
					}
				} else if strings.HasPrefix(pattern, "~/") {
					patterns = append(patterns, scopedPattern{pattern: filepath.Join(escapeGlobPath(home), strings.TrimPrefix(pattern, "~/"))})
				} else {
					patterns = append(patterns, scopedPattern{pattern: pattern})
				}
			}
			for _, pattern := range patterns {
				paths, err := filepath.Glob(pattern.pattern)
				if err != nil {
					return nil, fmt.Errorf(tr("应用 %s 的路径模式无效：%w"), name, err)
				}
				for _, path := range paths {
					info, err := os.Lstat(path)
					if os.IsNotExist(err) {
						continue
					}
					if err != nil {
						return nil, fmt.Errorf(tr("无法访问应用 %s 的目录：%w"), name, err)
					}
					if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
						continue
					}
					root, err := canonicalDirectory(path)
					if err != nil {
						return nil, err
					}
					findRoot, key := root, root
					if rule.Scope == "roots" {
						base := pattern.base.findRoot
						if base == "" {
							base = pattern.base.root
						}
						if relative, err := filepath.Rel(pattern.base.root, root); err == nil {
							findRoot = base
							if relative != "." {
								findRoot = strings.TrimRight(base, string(filepath.Separator)) + string(filepath.Separator) + relative
							}
						}
						key += "\x00" + findRoot
					}
					if !seen[key] {
						seen[key] = true
						targets = append(targets, scanTarget{root: root, findRoot: findRoot, filter: rule.filter, rule: rule, appName: preset.Name})
					}
				}
			}
		}

	}
	return targets, nil
}

func printAppPresets(out io.Writer, presets []appPreset) {
	for _, preset := range presets {
		fmt.Fprintf(out, "%s · %s\n", safeText(preset.ID), safeText(preset.Name))
		if description := preset.Description.text(); description != "" {
			fmt.Fprintf(out, "  %s\n", safeText(description))
		}
		if preset.Query != "" {
			fmt.Fprintf(out, "  query: %s\n", safeText(preset.Query))
		}
		if preset.Ref != "" {
			fmt.Fprintf(out, "  ref: %s\n", safeText(preset.Ref))
		}
		if preset.Roots != nil {
			fmt.Fprintf(out, "  roots: %s\n", safeText(preset.Roots.Mode))
			for _, path := range preset.Roots.Paths {
				fmt.Fprintf(out, "    %s\n", safeText(path))
			}
		}
		if preset.Aggregate != nil {
			fmt.Fprintf(out, "  aggregate: %s · %s\n", safeText(preset.Aggregate.ID), safeText(preset.Aggregate.Name))
		}
		for index, source := range preset.Sources {
			mode := source.Roots.Mode
			if mode == "" {
				mode = "inherit"
			}
			fmt.Fprintf(out, "  source %d · roots: %s\n", index+1, mode)
			if resolver := source.Roots.Resolver; resolver != nil {
				fmt.Fprintf(out, "    resolver: %q\n", resolver.Command)
			}
			for _, path := range source.Roots.Paths {
				fmt.Fprintf(out, "    %s\n", safeText(path))
			}
			for _, selection := range []struct {
				label string
				query selectExpression
			}{{"files", source.Select.Files}, {"directories", source.Select.Directories}} {
				if selection.query == "" {
					continue
				}
				value := string(selection.query)
				if selection.query == selectAll {
					value = tr("全部")
				}
				fmt.Fprintf(out, "    %s: %s\n", selection.label, safeText(value))
			}
		}
		if len(preset.Children) > 0 {
			for _, local := range sortedChildIDs(preset.Children) {
				child := preset.Children[local]
				child.ID = treeChildID(preset.ID, local)
				printAppPresets(out, []appPreset{child})
			}
		}
		for _, rule := range preset.Rules {
			fmt.Fprintf(out, "  %s\n", safeText(rule.Name))
			if rule.Scope == "" {
				fmt.Fprintln(out, tr("    固定路径：独立于传入根目录"))
			}
			if rule.Entry == "directory" {
				fmt.Fprintln(out, tr("    整目录：递归汇总大小，整体收集或移入废纸篓"))
			}
			if rule.Scope == "project" {
				fmt.Fprintf(out, tr("    项目内递归查找：%s（目录参数指定起点，默认当前目录）\n"), safeText(strings.Join(rule.DirectoryNames, ", ")))
			}
			if rule.Scope == "roots" {
				fmt.Fprintln(out, tr("    在指定的全部扫描根中查找文件，省略根时使用当前目录"))
			}
			if rule.RequireMarkers {
				fmt.Fprintf(out, tr("    父目录项目标识：%s\n"), safeText(strings.Join(rule.ProjectMarkers, ", ")))
			}
			if len(rule.DirectoryMarkers) > 0 {
				fmt.Fprintf(out, tr("    候选目录内标识文件：%s\n"), safeText(strings.Join(rule.DirectoryMarkers, ", ")))
			}
			if len(rule.ExcludeAncestors) > 0 {
				fmt.Fprintf(out, tr("    排除祖先目录：%s\n"), safeText(strings.Join(rule.ExcludeAncestors, ", ")))
			}
			for _, path := range rule.Paths {
				fmt.Fprintf(out, "    %s\n", safeText(path))
			}
			if len(rule.Include) > 0 {
				fmt.Fprintf(out, tr("    包含：%s\n"), safeText(strings.Join(rule.Include, ",")))
			}
			if len(rule.Exclude) > 0 {
				fmt.Fprintf(out, tr("    排除：%s\n"), safeText(strings.Join(rule.Exclude, ",")))
			}
		}
	}
}

func validPresetName(name string) bool {
	return name != "" && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-_") == ""
}

func escapeGlobPath(path string) string {
	return strings.NewReplacer("\\", "\\\\", "[", "\\[", "*", "\\*", "?", "\\?").Replace(path)
}

func validateDirectoryRule(rule appRule) error {
	if rule.Scope != "" && rule.Scope != "home" && rule.Scope != "project" && rule.Scope != "roots" {
		return fmt.Errorf(tr("不支持的路径范围 %q"), rule.Scope)
	}
	if rule.Scope == "roots" && rule.Entry == "directory" {
		return fmt.Errorf("%s", tr("roots 范围用于文件类型规则，整目录规则请使用 project"))
	}
	if rule.Entry != "" && rule.Entry != "file" && rule.Entry != "directory" {
		return fmt.Errorf(tr("不支持的条目类型 %q"), rule.Entry)
	}
	if rule.Scope == "project" && (rule.Entry != "directory" || len(rule.DirectoryNames) == 0) {
		return fmt.Errorf("%s", tr("项目规则需要整目录条目和 directory_names"))
	}
	if rule.Entry != "directory" && (len(rule.DirectoryNames)+len(rule.ProjectMarkers)+len(rule.SkipDirs)+len(rule.DirectoryMarkers)+len(rule.ExcludeAncestors) > 0 || rule.ProjectPlist != "" || rule.ProjectKey != "") {
		return fmt.Errorf("%s", tr("项目识别和目录匹配字段需要 directory 条目类型"))
	}
	if rule.Scope != "project" && (len(rule.DirectoryNames)+len(rule.ProjectMarkers)+len(rule.SkipDirs)+len(rule.DirectoryMarkers)+len(rule.ExcludeAncestors) > 0) {
		return fmt.Errorf("%s", tr("目录名和项目标识字段需要 project 范围"))
	}
	if rule.Entry == "directory" && (len(rule.Include) > 0 || len(rule.Exclude) > 0) {
		return fmt.Errorf("%s", tr("整目录规则不能按文件扩展名过滤内部内容"))
	}
	if rule.RequireMarkers && len(rule.ProjectMarkers) == 0 {
		return fmt.Errorf("%s", tr("require_markers 需要 project_markers"))
	}
	patterns := append(append(append([]string{}, rule.DirectoryNames...), rule.ProjectMarkers...), rule.SkipDirs...)
	patterns = append(append(patterns, rule.DirectoryMarkers...), rule.ExcludeAncestors...)
	for _, pattern := range patterns {
		if pattern == "" || pattern == "." || pattern == ".." || strings.ContainsAny(pattern, "/\\") {
			return fmt.Errorf(tr("目录名及项目标识必须是单个名称模式：%q"), pattern)
		}
		if _, err := filepath.Match(pattern, ""); err != nil {
			return err
		}
	}
	if (rule.ProjectPlist == "") != (rule.ProjectKey == "") ||
		(rule.ProjectPlist != "" && (filepath.Base(rule.ProjectPlist) != rule.ProjectPlist || rule.ProjectPlist == "..")) {
		return fmt.Errorf("%s", tr("项目元数据需要有效的 project_plist 文件名和 project_key"))
	}
	return nil
}
