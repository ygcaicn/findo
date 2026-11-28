package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// A string preserves the source namespace. An object may rename it, with "."
// resolving to the importing document's effective namespace.
type ruleExtension struct {
	Source    string  `json:"source,omitempty"` // Legacy string/object locator.
	URL       string  `json:"url,omitempty"`
	Path      string  `json:"path,omitempty"`
	Namespace *string `json:"namespace,omitempty"`
}

func (extension *ruleExtension) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	*extension = ruleExtension{}
	if len(data) > 0 && data[0] == '"' {
		if err := json.Unmarshal(data, &extension.Source); err != nil {
			return err
		}
		extension.Namespace = nil
	} else {
		type plain ruleExtension
		if err := decodeStrictJSON(data, (*plain)(extension)); err != nil {
			return err
		}
	}
	if extension.Source != "" {
		if strings.Contains(extension.Source, "://") {
			if extension.URL != "" {
				return fmt.Errorf("extends cannot declare both source URL and url")
			}
		} else if extension.Path != "" {
			return fmt.Errorf("extends cannot declare both source path and path")
		}
	}
	if strings.TrimSpace(extension.locator()) == "" {
		return fmt.Errorf("extends requires url or path")
	}
	if rawURL := extension.remoteURL(); rawURL != "" {
		if err := validateRulePackURL(rawURL); err != nil {
			return fmt.Errorf("extends url: %w", err)
		}
	}
	if path := extension.localPath(); path != "" && (strings.TrimSpace(path) == "" || strings.Contains(path, "://") || strings.ContainsRune(path, 0)) {
		return fmt.Errorf("extends path must be a nonempty filesystem path")
	}
	if extension.Namespace != nil && *extension.Namespace != "." && (!validPresetName(*extension.Namespace) || *extension.Namespace == "core") {
		return fmt.Errorf("extends namespace must be . or a non-reserved namespace")
	}
	return nil
}

func (extension ruleExtension) MarshalJSON() ([]byte, error) {
	if extension.Namespace == nil && extension.URL == "" && extension.Path == "" {
		return json.Marshal(extension.Source)
	}
	type plain ruleExtension
	return json.Marshal(plain(extension))
}

func (extension ruleExtension) remoteURL() string {
	if extension.URL != "" {
		return extension.URL
	}
	if strings.Contains(extension.Source, "://") {
		return extension.Source
	}
	return ""
}

func (extension ruleExtension) localPath() string {
	if extension.Path != "" {
		return extension.Path
	}
	if extension.remoteURL() != extension.Source {
		return extension.Source
	}
	return ""
}

func (extension ruleExtension) locator() string {
	if rawURL := extension.remoteURL(); rawURL != "" {
		return rawURL
	}
	return extension.localPath()
}

func (extension ruleExtension) resolvePath(declaringFile string) (string, error) {
	path := extension.localPath()
	if path == "" {
		return "", nil
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if path == "~" {
			return home, nil
		}
		return filepath.Join(home, strings.TrimPrefix(path, "~/")), nil
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(filepath.Dir(declaringFile), path)
	}
	return filepath.Abs(path)
}

func (extension ruleExtension) targetNamespace(current, original string) string {
	if extension.Namespace == nil {
		return original
	}
	if *extension.Namespace == "." {
		return current
	}
	return *extension.Namespace
}

func remapRuleReference(reference, from, to string) string {
	parts := strings.SplitN(reference, "@", 2)
	if from == "" || len(parts) != 2 || !strings.EqualFold(parts[1], from) {
		return reference
	}
	if to == "" {
		return parts[0]
	}
	return parts[0] + "@" + to
}

// Rewrite actual rule tokens only: paths, patterns and quoted literals that
// happen to contain @namespace keep their meaning and original spelling.
func remapRuleQuery(query, from, to string) (string, error) {
	if from == "" || from == to || query == "" || query == string(selectAll) {
		return query, nil
	}
	tokens, err := tokenizeListSearch(query)
	if err != nil {
		return "", err
	}
	runes := []rune(query)
	var result strings.Builder
	last := 0
	for i, token := range tokens {
		if token.mode != "rule" {
			continue
		}
		ref := remapRuleReference(token.value, from, to)
		if ref == token.value {
			continue
		}
		end := len(runes)
		if i+1 < len(tokens) {
			end = tokens[i+1].pos - 1
		}
		for end > token.pos-1 && unicode.IsSpace(runes[end-1]) {
			end--
		}
		result.WriteString(string(runes[last : token.pos-1]))
		result.WriteString("rule:" + ref)
		last = end
	}
	result.WriteString(string(runes[last:]))
	return result.String(), nil
}

func remapConfigurationNamespace(document *configDocument, presets []appPreset, from, to string) error {
	if from == to {
		return nil
	}
	remapDisplay := func(display *displaySpec) {
		if display.Badges != nil {
			for i, badge := range *display.Badges {
				(*display.Badges)[i] = remapRuleReference(badge, from, to)
			}
		}
	}
	var remapPreset func(*appPreset) error
	remapPreset = func(preset *appPreset) error {
		var err error
		preset.Query, err = remapRuleQuery(preset.Query, from, to)
		if err != nil {
			return err
		}
		preset.Ref = remapRuleReference(preset.Ref, from, to)
		remapDisplay(&preset.Display)
		for i := range preset.Sources {
			selection := &preset.Sources[i].Select
			for _, value := range []*selectExpression{&selection.Files, &selection.Directories} {
				query, err := remapRuleQuery(string(*value), from, to)
				if err != nil {
					return err
				}
				*value = selectExpression(query)
			}
		}
		for id, child := range preset.Children {
			if err := remapPreset(&child); err != nil {
				return err
			}
			preset.Children[id] = child
		}
		return nil
	}
	for i := range presets {
		if err := remapPreset(&presets[i]); err != nil {
			return err
		}
	}
	for id, classifier := range document.Classifiers {
		var err error
		classifier.When, err = remapRuleQuery(classifier.When, from, to)
		if err != nil {
			return err
		}
		remapDisplay(&classifier.Display)
		document.Classifiers[id] = classifier
	}
	return nil
}

type rulePackConfigurationLoader struct {
	result         *appConfiguration
	registry       rulePackRegistry
	byURL          map[string]installedRulePack
	loaded         map[string]bool
	requireConsent bool
}

func newRulePackConfigurationLoader(result *appConfiguration, registry rulePackRegistry, installed []installedRulePack, requireConsent bool) *rulePackConfigurationLoader {
	loader := &rulePackConfigurationLoader{result: result, registry: registry, byURL: map[string]installedRulePack{}, loaded: map[string]bool{}, requireConsent: requireConsent}
	for _, entry := range installed {
		loader.byURL[entry.source.URL] = entry
		loader.byURL[entry.source.UpdateURL] = entry
	}
	return loader
}

func (loader *rulePackConfigurationLoader) load(entry installedRulePack, namespace string) error {
	key := entry.pack.ID + "@" + namespace
	if loader.loaded[key] {
		return nil
	}
	if loader.registry.disabled(namespace) {
		return fmt.Errorf("inherited namespace %s is disabled", namespace)
	}
	source, pack, path := entry.source, entry.pack, entry.path
	if loader.requireConsent && len(pack.resolvers) > 0 && !source.Current.ResolversTrusted {
		return fmt.Errorf("rule pack %s resolver/hook execution has not been confirmed; reinstall with findo rule add %s", pack.ID, source.URL)
	}
	for _, extension := range pack.Extends {
		parent, ok := loader.byURL[extension.remoteURL()]
		if !ok {
			return fmt.Errorf("inherited URL is not installed; run findo rule add %s", extension.remoteURL())
		}
		target := extension.targetNamespace(namespace, parent.pack.ID)
		if err := loader.load(parent, target); err != nil {
			return err
		}
	}
	document, presets, err := decodeConfig(pack.Config, filepath.Dir(path))
	if err != nil {
		return err
	}
	if err := remapConfigurationNamespace(&document, presets, pack.ID, namespace); err != nil {
		return err
	}
	if pack.ID == "official" && pack.Version == "1.0.0" {
		for _, legacy := range legacyCleanupRules() {
			if loader.result.RuleOrigins[legacy.ID] == "" {
				loader.result.Presets = append(loader.result.Presets, legacy)
				loader.result.RuleOrigins[legacy.ID] = "core"
			}
		}
	}
	if namespace != "" {
		document, presets = namespaceConfiguration(document, presets, namespace)
		loader.result.KnownNamespaces[namespace] = true
	}
	// Authorization and hook working directories follow the source snapshot,
	// even when its public rule names are imported into another namespace.
	bindRuleHookOrigins(presets, ruleHookOrigin{Path: path, SHA256: source.Current.SHA256, Namespace: pack.ID, Remote: true})
	if err := loader.result.mergeDocument(document, presets, source.ID+"@"+pack.Version); err != nil {
		return err
	}
	if !containsString(loader.result.Files, path) {
		loader.result.Files = append(loader.result.Files, path)
	}
	loader.loaded[key] = true
	return nil
}

func (loader *rulePackConfigurationLoader) loadRoots(installed []installedRulePack) error {
	parents := map[string]bool{}
	for _, entry := range installed {
		for _, extension := range entry.pack.Extends {
			parents[loader.byURL[extension.remoteURL()].pack.ID] = true
		}
	}
	for _, entry := range installed {
		if !parents[entry.pack.ID] {
			if err := loader.load(entry, entry.pack.ID); err != nil {
				return err
			}
		}
	}
	return nil
}
