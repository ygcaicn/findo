package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type rootSpec struct {
	Mode     string        `json:"mode,omitempty"`
	Paths    []string      `json:"paths,omitempty"`
	Resolver *resolverSpec `json:"resolver,omitempty"`
}
type selectExpression string

const selectAll selectExpression = "\x00all"

func (value *selectExpression) UnmarshalJSON(data []byte) error {
	if bytes.Equal(data, []byte("true")) {
		*value = selectAll
		return nil
	}
	if bytes.Equal(data, []byte("false")) {
		*value = ""
		return nil
	}
	var query string
	if err := json.Unmarshal(data, &query); err != nil {
		return fmt.Errorf("%s", tr("select 条件需要表达式字符串或 true/false"))
	}
	if strings.TrimSpace(query) == "" {
		return fmt.Errorf("%s", tr("select 表达式不能为空；可用 false 禁用"))
	}
	*value = selectExpression(query)
	return nil
}
func (value selectExpression) MarshalJSON() ([]byte, error) {
	if value == selectAll {
		return []byte("true"), nil
	}
	if value == "" {
		return []byte("false"), nil
	}
	return json.Marshal(string(value))
}

type sourceSelection struct {
	Files       selectExpression `json:"files,omitempty"`
	Directories selectExpression `json:"directories,omitempty"`
}
type sourceSpec struct {
	Roots  rootSpec        `json:"roots,omitempty"`
	Select sourceSelection `json:"select"`
}
type metadataName struct {
	File  string `json:"file"`
	Field string `json:"field"`
}
type projectSpec struct {
	Resolver string        `json:"resolver"`
	Markers  []string      `json:"markers,omitempty"`
	NameFrom *metadataName `json:"name_from,omitempty"`
}
type displaySpec struct {
	Icon      *string   `json:"icon,omitempty"`
	Badges    *[]string `json:"badges,omitempty"`
	Name      *string   `json:"name,omitempty"`
	Fallback  *string   `json:"fallback,omitempty"`
	Secondary *string   `json:"secondary,omitempty"`
	Tip       *string   `json:"tip,omitempty"`
}
type classifierSpec struct {
	Labels   *[]string     `json:"labels,omitempty"`
	When     string        `json:"when,omitempty"`
	Priority *int          `json:"priority,omitempty"`
	Category string        `json:"category,omitempty"`
	Project  *projectSpec  `json:"project,omitempty"`
	Resolver *resolverSpec `json:"resolver,omitempty"`
	Display  displaySpec   `json:"display,omitempty"`
	user     bool
}
type badgeSpec struct {
	Icon  string `json:"icon"`
	Label string `json:"label"`
	Tip   string `json:"tip,omitempty"`
}
type configDocument struct {
	Version     int                       `json:"version"`
	Rules       map[string]appPreset      `json:"rules,omitempty"`
	Classifiers map[string]classifierSpec `json:"classifiers,omitempty"`
	Badges      map[string]badgeSpec      `json:"badges,omitempty"`
}
type appConfiguration struct {
	Presets     []appPreset
	Classifiers map[string]classifierSpec
	Badges      map[string]badgeSpec
	Files       []string
}

func decodeConfig(data []byte, base string) (configDocument, []appPreset, error) {
	var document configDocument
	var decoded any
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&decoded); err != nil {
		return document, nil, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return document, nil, fmt.Errorf("%s", tr("配置必须只有一个 YAML/JSON 文档"))
	}
	encoded, err := json.Marshal(decoded)
	if err != nil {
		return document, nil, err
	}
	if _, legacy := decoded.([]any); legacy {
		presets, err := loadAppPresets(encoded)
		return document, presets, err
	}
	jsonDecoder := json.NewDecoder(bytes.NewReader(encoded))
	jsonDecoder.DisallowUnknownFields()
	if err := jsonDecoder.Decode(&document); err != nil {
		return document, nil, err
	}
	if document.Version != 1 {
		return document, nil, fmt.Errorf("%s", tr("配置需要 version: 1"))
	}
	var ids []string
	for id := range document.Rules {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var presets []appPreset
	for _, id := range ids {
		preset := document.Rules[id]
		if preset.ID != "" && preset.ID != id {
			return document, nil, fmt.Errorf(tr("规则键 %s 与 id 不一致"), id)
		}
		preset.ID = id
		if preset.Name == "" {
			preset.Name = id
		}
		for index := range preset.Sources {
			source := &preset.Sources[index]
			if source.Roots.Mode == "" {
				source.Roots.Mode = "inherit"
				if len(source.Roots.Paths) > 0 || source.Roots.Resolver != nil {
					source.Roots.Mode = "replace"
				}
			}
			switch source.Roots.Mode {
			case "inherit":
				if len(source.Roots.Paths) > 0 || source.Roots.Resolver != nil {
					return document, nil, fmt.Errorf(tr("规则 %s：inherit 不接受 paths 或 resolver"), id)
				}
			case "replace", "append":
				if len(source.Roots.Paths) == 0 && source.Roots.Resolver == nil {
					return document, nil, fmt.Errorf(tr("规则 %s：%s 需要 paths 或 resolver"), id, source.Roots.Mode)
				}
			default:
				return document, nil, fmt.Errorf(tr("规则 %s：未知根模式 %s"), id, source.Roots.Mode)
			}
			if resolver := source.Roots.Resolver; resolver != nil {
				resolver.base = base
				if err := resolver.validate(); err != nil {
					return document, nil, fmt.Errorf(tr("规则 %s：%w"), id, err)
				}
			}
			for pathIndex, path := range source.Roots.Paths {
				if strings.TrimSpace(path) == "" {
					return document, nil, fmt.Errorf(tr("规则 %s：根路径不能为空"), id)
				}
				if source.Roots.Resolver != nil {
					clean := filepath.Clean(path)
					if filepath.IsAbs(path) || strings.HasPrefix(path, "~") || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
						return document, nil, fmt.Errorf(tr("规则 %s：resolver paths 必须位于返回的根目录内"), id)
					}
				} else if !filepath.IsAbs(path) && !strings.HasPrefix(path, "~/") && path != "~" {
					path = filepath.Join(escapeGlobPath(base), path)
				}
				if _, err := filepath.Match(path, ""); err != nil {
					return document, nil, fmt.Errorf(tr("规则 %s：%w"), id, err)
				}
				source.Roots.Paths[pathIndex] = path
			}
		}
		presets = append(presets, preset)
	}
	if len(presets) > 0 {
		encoded, err := json.Marshal(presets)
		if err != nil {
			return document, nil, err
		}
		presets, err = loadAppPresets(encoded)
		if err != nil {
			return document, nil, err
		}
		// The JSON round trip validates legacy rules; retain each resolver's
		// configuration directory, which is runtime state rather than config.
		for i := range presets {
			for j := range presets[i].Sources {
				if resolver := presets[i].Sources[j].Roots.Resolver; resolver != nil {
					resolver.base = base
				}
			}
		}
	}
	for id, classifier := range document.Classifiers {
		if classifier.Resolver != nil {
			classifier.Resolver.base = base
			if err := classifier.Resolver.validate(); err != nil {
				return document, nil, fmt.Errorf(tr("识别器 %s：%w"), id, err)
			}
		}
	}
	return document, presets, nil
}
func defaultRuleFiles(home string) []string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	for _, name := range []string{"rules.yaml", "rules.yml", "rules.json"} {
		path := filepath.Join(base, "findo", name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return []string{path}
		}
	}
	return nil
}
func loadConfiguration(paths []string) (appConfiguration, error) {
	presets, err := loadAppPresets(builtinAppPresets)
	if err != nil {
		return appConfiguration{}, err
	}
	localizeBuiltinPresets(presets)
	classifiers, badges := builtinPresentation()
	result := appConfiguration{Presets: presets, Classifiers: classifiers, Badges: badges}
	home, err := os.UserHomeDir()
	if err != nil {
		return result, err
	}
	paths = append(defaultRuleFiles(home), paths...)
	seen := map[string]bool{}
	for _, path := range paths {
		if strings.HasPrefix(path, "~/") {
			path = filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return result, err
		}
		identity, resolveErr := filepath.EvalSymlinks(path)
		if resolveErr != nil {
			return result, resolveErr
		}
		if seen[identity] {
			continue
		}
		seen[identity] = true
		data, err := os.ReadFile(path)
		if err != nil {
			return result, err
		}
		document, extra, err := decodeConfig(data, filepath.Dir(path))
		if err != nil {
			return result, fmt.Errorf("%s：%w", path, err)
		}
		for _, preset := range extra {
			existing := -1
			for index, original := range result.Presets {
				if original.ID == preset.ID {
					existing = index
					break
				}
			}
			if existing >= 0 {
				if !preset.Override {
					return result, fmt.Errorf(tr("规则 %s 已存在；显式 override: true 才能替换"), preset.ID)
				}
				result.Presets[existing] = preset
			} else {
				if preset.Override {
					return result, fmt.Errorf(tr("规则 %s 不存在，无法 override"), preset.ID)
				}
				result.Presets = append(result.Presets, preset)
			}
		}
		for id, classifier := range document.Classifiers {
			classifier.user = true
			if original, ok := result.Classifiers[id]; ok {
				classifier = mergeClassifier(original, classifier)
			}
			result.Classifiers[id] = classifier
		}
		for id, badge := range document.Badges {
			if original, ok := result.Badges[id]; ok {
				if badge.Icon == "" {
					badge.Icon = original.Icon
				}
				if badge.Label == "" {
					badge.Label = original.Label
				}
				if badge.Tip == "" {
					badge.Tip = original.Tip
				}
			}
			result.Badges[id] = badge
		}
		result.Files = append(result.Files, path)
	}
	return result, nil
}
func mergeClassifier(original, override classifierSpec) classifierSpec {
	result := override
	if result.Labels == nil {
		result.Labels = original.Labels
	}
	if result.When == "" {
		result.When = original.When
	}
	if result.Category == "" {
		result.Category = original.Category
	}
	if result.Priority == nil {
		result.Priority = original.Priority
	}
	if result.Project == nil {
		result.Project = original.Project
	}
	if result.Resolver == nil {
		result.Resolver = original.Resolver
	}
	old, next := original.Display, &result.Display
	if next.Icon == nil {
		next.Icon = old.Icon
	}
	if next.Badges == nil {
		next.Badges = old.Badges
	}
	if next.Name == nil {
		next.Name = old.Name
	}
	if next.Fallback == nil {
		next.Fallback = old.Fallback
	}
	if next.Secondary == nil {
		next.Secondary = old.Secondary
	}
	if next.Tip == nil {
		next.Tip = old.Tip
	}
	return result
}
