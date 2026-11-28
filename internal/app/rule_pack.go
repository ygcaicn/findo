package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"gopkg.in/yaml.v3"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const officialRulePackURL = "https://raw.githubusercontent.com/ygcaicn/findo/main/rules/official.yaml"
const macosRulePackURL = "https://raw.githubusercontent.com/ygcaicn/findo/main/rules/macos-caches.yaml"
const maxRulePackBytes = 2 << 20

var rulePackVersionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
var rulePackDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type rulePack struct {
	Description     ruleDescription `json:"description,omitempty"`
	SchemaVersion   int             `json:"schema_version"`
	ID              string          `json:"namespace"`
	UpdateURL       string          `json:"update_url"`
	Extends         []ruleExtension `json:"extends,omitempty"`
	Version         string          `json:"version"`
	MinFindoVersion string          `json:"min_findo_version"`
	Config          json.RawMessage `json:"config"`
	resolvers       []rulePackResolver
}
type rulePackRevision struct {
	Version          string    `json:"version"`
	SHA256           string    `json:"sha256"`
	InstalledAt      time.Time `json:"installed_at"`
	ResolversTrusted bool      `json:"resolvers_trusted,omitempty"` // All executable declarations in this snapshot, including hooks.
}
type rulePackSource struct {
	Trusted   bool               `json:"trusted"`
	ID        string             `json:"id"`
	URL       string             `json:"url"`
	UpdateURL string             `json:"update_url"`
	Current   rulePackRevision   `json:"current"`
	Pinned    bool               `json:"pinned,omitempty"`
	History   []rulePackRevision `json:"history"`
}
type rulePackRegistry struct {
	Version            int              `json:"version"`
	Sources            []rulePackSource `json:"sources"`
	DisabledNamespaces []string         `json:"disabled_namespaces,omitempty"`
}
type rulePackStore struct {
	root   string
	client *http.Client
	input  io.Reader
}

func newRulePackStore() (rulePackStore, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return rulePackStore{}, err
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	if !filepath.IsAbs(base) {
		return rulePackStore{}, fmt.Errorf("XDG_CONFIG_HOME must be absolute")
	}
	return rulePackStore{root: filepath.Join(base, "findo", "rule-packs"), client: &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many rule source redirects")
			}
			return validateRulePackURL(req.URL.String())
		},
	}}, nil
}
func validateRulePackURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" {
		return fmt.Errorf("rule source must be an HTTPS URL without credentials or fragment")
	}
	return nil
}
func decodeStrictJSON(data []byte, result any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(result); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("expected one JSON object")
	}
	return nil
}
func compareRulePackVersions(a, b string) (int, error) {
	if !rulePackVersionPattern.MatchString(a) || !rulePackVersionPattern.MatchString(b) {
		return 0, fmt.Errorf("rule versions must be stable X.Y.Z versions: %q, %q", a, b)
	}
	left, err := parseUpdateVersion(a)
	if err != nil {
		return 0, err
	}
	right, err := parseUpdateVersion(b)
	if err != nil {
		return 0, err
	}
	for i, n := range left.parts {
		if n < right.parts[i] {
			return -1, nil
		}
		if n > right.parts[i] {
			return 1, nil
		}
	}
	return 0, nil
}
func decodeRulePack(data []byte) (rulePack, error) {
	var pack rulePack
	if len(data) > maxRulePackBytes {
		return pack, fmt.Errorf("rule pack exceeds 2 MiB")
	}
	var decoded any
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&decoded); err != nil {
		return pack, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return pack, fmt.Errorf("expected one YAML/JSON document")
	}
	encoded, err := json.Marshal(decoded)
	if err != nil {
		return pack, err
	}
	if err := decodeStrictJSON(encoded, &pack); err != nil {
		return pack, err
	}
	if pack.SchemaVersion != 1 || !validPresetName(pack.ID) || pack.ID == "core" {
		return pack, fmt.Errorf("invalid rule pack schema_version or namespace")
	}
	if err := validateRulePackURL(pack.UpdateURL); err != nil {
		return pack, fmt.Errorf("update_url: %w", err)
	}
	if len(pack.Extends) > 16 {
		return pack, fmt.Errorf("a rule pack can extend at most 16 sources")
	}
	for _, parent := range pack.Extends {
		if err := validateRulePackURL(parent.remoteURL()); err != nil {
			return pack, fmt.Errorf("extends: %w", err)
		}
	}
	if _, err := compareRulePackVersions(pack.Version, pack.Version); err != nil {
		return pack, err
	}
	minimum, err := parseUpdateVersion(pack.MinFindoVersion)
	if err != nil || minimum.prerelease {
		return pack, fmt.Errorf("invalid min_findo_version")
	}
	current, err := parseUpdateVersion(version)
	if err != nil {
		return pack, err
	}
	for i, n := range minimum.parts {
		if n > current.parts[i] {
			return pack, fmt.Errorf("rule pack %s needs findo >= %s", pack.ID, pack.MinFindoVersion)
		}
		if n < current.parts[i] {
			break
		}
	}
	var original configDocument
	if err := json.Unmarshal(pack.Config, &original); err != nil {
		return pack, err
	}
	var rawPresets []appPreset
	for id, preset := range original.Rules {
		preset.ID = id
		rawPresets = append(rawPresets, preset)
	}
	for _, preset := range flattenedDefinitions(rawPresets) {
		if preset.Roots != nil && preset.Roots.Resolver == nil {
			for _, path := range preset.Roots.Paths {
				if !filepath.IsAbs(path) && !strings.HasPrefix(path, "~/") && path != "~" {
					return pack, fmt.Errorf("rule pack root paths must be absolute or use ~")
				}
			}
		}
		for _, source := range preset.Sources {
			if source.Roots.Resolver != nil {
				continue // Resolver paths are relative suffixes, validated by decodeConfig.
			}
			for _, path := range source.Roots.Paths {
				if !filepath.IsAbs(path) && !strings.HasPrefix(path, "~/") && path != "~" {
					return pack, fmt.Errorf("rule pack source paths must be absolute or use ~")
				}
			}
		}
	}
	document, presets, err := decodeConfig(pack.Config, "/")
	if err != nil {
		return pack, err
	}
	if len(document.Extends) > 0 {
		return pack, fmt.Errorf("package inheritance belongs in top-level extends")
	}
	if document.Namespace != "" && document.Namespace != pack.ID {
		return pack, fmt.Errorf("config namespace differs from package namespace")
	}
	for _, preset := range flattenedDefinitions(presets) {
		if preset.Roots != nil && preset.Roots.Resolver != nil {
			pack.resolvers = append(pack.resolvers, rulePackResolver{owner: fmt.Sprintf("rule:%s@%s roots", preset.ID, pack.ID), spec: *preset.Roots.Resolver})
		}
		if preset.Resolver != nil {
			pack.resolvers = append(pack.resolvers, rulePackResolver{owner: fmt.Sprintf("rule:%s@%s select", preset.ID, pack.ID), spec: *preset.Resolver})
		}
		for _, hook := range []struct {
			name string
			spec *resolverSpec
		}{{"before_trash", preset.Hooks.BeforeTrash}, {"after_undo_trash", preset.Hooks.AfterUndoTrash}} {
			if hook.spec != nil {
				pack.resolvers = append(pack.resolvers, rulePackResolver{
					owner: fmt.Sprintf("rule:%s@%s hooks.%s", preset.ID, pack.ID, hook.name), spec: *hook.spec,
				})
			}
		}
		for index, source := range preset.Sources {
			if source.Roots.Resolver != nil {
				pack.resolvers = append(pack.resolvers, rulePackResolver{
					owner: fmt.Sprintf("rule:%s@%s sources[%d].roots", preset.ID, pack.ID, index),
					spec:  *source.Roots.Resolver,
				})
				continue
			}
			for _, path := range source.Roots.Paths {
				if !filepath.IsAbs(path) && !strings.HasPrefix(path, "~/") && path != "~" {
					return pack, fmt.Errorf("rule pack source paths must be absolute or use ~")
				}
			}
		}
	}
	var classifierIDs []string
	for id := range document.Classifiers {
		classifierIDs = append(classifierIDs, id)
	}
	sort.Strings(classifierIDs)
	for _, id := range classifierIDs {
		classifier := document.Classifiers[id]
		if classifier.Resolver != nil {
			pack.resolvers = append(pack.resolvers, rulePackResolver{
				owner: fmt.Sprintf("classifier:%s@%s", id, pack.ID),
				spec:  *classifier.Resolver,
			})
		}
	}
	return pack, nil
}
func (store rulePackStore) registryPath() string { return filepath.Join(store.root, "registry.json") }
func (store rulePackStore) objectPath(digest string) string {
	return filepath.Join(store.root, "objects", digest+".yaml")
}
func (store rulePackStore) readRegistry() (rulePackRegistry, error) {
	registry := rulePackRegistry{Version: 1}
	data, err := os.ReadFile(store.registryPath())
	if os.IsNotExist(err) {
		return registry, nil
	}
	if err != nil {
		return registry, err
	}
	if len(data) > 4<<20 {
		return registry, fmt.Errorf("rule registry exceeds size limit")
	}
	if err := decodeStrictJSON(data, &registry); err != nil {
		return registry, err
	}
	if registry.Version != 1 {
		return registry, fmt.Errorf("unsupported rule registry version")
	}
	disabled := map[string]bool{}
	for _, namespace := range registry.DisabledNamespaces {
		if !validPresetName(namespace) || namespace == "core" || disabled[namespace] {
			return registry, fmt.Errorf("invalid disabled namespace")
		}
		disabled[namespace] = true
	}
	ids, urls := map[string]bool{}, map[string]bool{}
	for _, source := range registry.Sources {
		if !source.Trusted || !validPresetName(source.ID) || source.ID == "core" || ids[source.ID] || urls[source.URL] {
			return registry, fmt.Errorf("invalid or duplicate rule source")
		}
		if err := validateRulePackURL(source.UpdateURL); err != nil {
			return registry, err
		}
		if err := validateRulePackURL(source.URL); err != nil {
			return registry, err
		}
		ids[source.ID], urls[source.URL] = true, true
		found := false
		versions := map[string]bool{}
		for _, revision := range source.History {
			if !rulePackDigestPattern.MatchString(revision.SHA256) || versions[revision.Version] {
				return registry, fmt.Errorf("invalid rule revision history")
			}
			if _, err := compareRulePackVersions(revision.Version, revision.Version); err != nil {
				return registry, err
			}
			versions[revision.Version] = true
			found = found || revision == source.Current
		}
		if !found {
			return registry, fmt.Errorf("current revision missing from rule history")
		}
	}
	return registry, nil
}
func (store rulePackStore) readRevision(id string, revision rulePackRevision) (rulePack, string, error) {
	if !rulePackDigestPattern.MatchString(revision.SHA256) {
		return rulePack{}, "", fmt.Errorf("invalid rule revision checksum")
	}
	path := store.objectPath(revision.SHA256)
	data, err := os.ReadFile(path)
	if err != nil {
		return rulePack{}, path, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != revision.SHA256 {
		return rulePack{}, path, fmt.Errorf("rule pack %s checksum mismatch", id)
	}
	pack, err := decodeRulePack(data)
	if err == nil && (pack.ID != id || pack.Version != revision.Version) {
		err = fmt.Errorf("rule pack identity mismatch")
	}
	return pack, path, err
}
func atomicRulePackWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".rule-tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}
func (store rulePackStore) validateRegistry(registry rulePackRegistry) error {
	return store.validateRegistryWithConsent(registry, false)
}
func (store rulePackStore) validateRegistryWithConsent(registry rulePackRegistry, requireResolverConsent bool) error {
	// Compile the complete candidate configuration before switching any active revision.
	// Validation never resolves roots or metadata, so it may inspect pending code.
	configuration, err := loadConfigurationWithPackConsent(nil, store, registry, requireResolverConsent)
	if err != nil {
		return err
	}
	catalog, err := newRuleCatalog(configuration.Presets)
	if err != nil {
		return err
	}
	if _, err := newPresentationEngine(configuration, catalog); err != nil {
		return err
	}
	return nil
}
func (store rulePackStore) saveRegistry(registry rulePackRegistry) error {
	if err := store.validateRegistryWithConsent(registry, true); err != nil {
		return err
	}
	data, err := json.MarshalIndent(registry, "", "  ")
	if err != nil {
		return err
	}
	return atomicRulePackWrite(store.registryPath(), append(data, '\n'))
}
func (store rulePackStore) download(ctx context.Context, source string) ([]byte, error) {
	if err := validateRulePackURL(source); err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "findo/"+version)
	response, err := store.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("rule source returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxRulePackBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxRulePackBytes {
		return nil, fmt.Errorf("rule pack exceeds 2 MiB")
	}
	return data, nil
}
func (store rulePackStore) stage(registry *rulePackRegistry, sourceURL string, data []byte, expectedID string) (string, error) {
	pack, err := decodeRulePack(data)
	if err != nil {
		return "", err
	}
	if expectedID != "" && pack.ID != expectedID {
		return "", fmt.Errorf("rule source changed id from %s to %s", expectedID, pack.ID)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	index := -1
	for i, source := range registry.Sources {
		if (source.URL == sourceURL || source.UpdateURL == sourceURL) && source.ID != pack.ID {
			return "", fmt.Errorf("rule source changed its id")
		}
		if source.ID == pack.ID {
			if source.URL != sourceURL && source.UpdateURL != sourceURL {
				return "", fmt.Errorf("rule pack %s is already subscribed from %s", pack.ID, source.URL)
			}
			index = i
		}
	}
	revision := rulePackRevision{Version: pack.Version, SHA256: digest, InstalledAt: time.Now().UTC()}
	if index >= 0 {
		source := &registry.Sources[index]
		if source.Pinned {
			return "", fmt.Errorf("rule pack %s is pinned; use rule update --unpin %s", pack.ID, pack.ID)
		}
		for _, old := range source.History {
			if old.Version == pack.Version && old.SHA256 != digest {
				return "", fmt.Errorf("rule pack %s version %s changed content; publish a new version", pack.ID, pack.Version)
			}
		}
		comparison, err := compareRulePackVersions(pack.Version, source.Current.Version)
		if err != nil {
			return "", err
		}
		if comparison < 0 {
			return "", fmt.Errorf("rule pack %s would downgrade; use rule rollback", pack.ID)
		}
		if comparison == 0 {
			if err := atomicRulePackWrite(store.objectPath(digest), data); err != nil {
				return "", err
			}
			return fmt.Sprintf("%s %s (unchanged)", pack.ID, pack.Version), nil
		}
		// A previously cached newer revision can be selected again after rollback.
		found := false
		for _, old := range source.History {
			if old.Version == pack.Version {
				revision, found = old, true
			}
		}
		if !found {
			source.History = append(source.History, revision)
		}
		source.Current = revision
		if source.UpdateURL != pack.UpdateURL {
			source.Trusted = false
		}
		source.UpdateURL = pack.UpdateURL
	} else {
		registry.Sources = append(registry.Sources, rulePackSource{ID: pack.ID, URL: sourceURL, UpdateURL: pack.UpdateURL, Current: revision, History: []rulePackRevision{revision}})

	}
	if err := atomicRulePackWrite(store.objectPath(digest), data); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s %s", pack.ID, pack.Version), nil
}

// Inheritance installs parent sources as independent namespaces. Their versions
// remain independently updateable and deletions are checked against this graph.
type installedRulePack struct {
	source rulePackSource
	pack   rulePack
	path   string
}

func (store rulePackStore) orderedPacks(registry rulePackRegistry) ([]installedRulePack, error) {
	entries := make([]installedRulePack, len(registry.Sources))
	byURL := map[string]int{}
	for i, source := range registry.Sources {
		entries[i].source = source
		for _, locator := range []string{source.URL, source.UpdateURL} {
			if old, exists := byURL[locator]; exists && old != i {
				return nil, fmt.Errorf("two namespaces share rule source %s", locator)
			}
			byURL[locator] = i
		}
		if registry.disabled(source.ID) {
			continue
		}
		pack, path, err := store.readRevision(source.ID, source.Current)
		if err != nil {
			return nil, err
		}
		if pack.UpdateURL != source.UpdateURL {
			return nil, fmt.Errorf("rule update_url does not match installed revision")
		}
		entries[i] = installedRulePack{source, pack, path}
	}
	states := make([]int, len(entries))
	var ordered []installedRulePack
	var visit func(int, int) error
	visit = func(i, depth int) error {
		if registry.disabled(entries[i].source.ID) {
			return fmt.Errorf("inherited namespace %s is disabled", entries[i].source.ID)
		}
		if states[i] == 1 {
			return fmt.Errorf("rule inheritance cycle at %s", entries[i].pack.ID)
		}
		if states[i] == 2 {
			return nil
		}
		if depth > 16 {
			return fmt.Errorf("rule inheritance exceeds 16 levels")
		}
		states[i] = 1
		for _, parent := range entries[i].pack.Extends {
			index, exists := byURL[parent.remoteURL()]
			if !exists {
				return fmt.Errorf("%s inherits missing source %s", entries[i].pack.ID, parent.remoteURL())
			}
			if err := visit(index, depth+1); err != nil {
				return err
			}
		}
		states[i] = 2
		ordered = append(ordered, entries[i])
		return nil
	}
	for i := range entries {
		if registry.disabled(entries[i].source.ID) {
			continue
		}
		if err := visit(i, 0); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}
func (store rulePackStore) stageTree(ctx context.Context, registry *rulePackRegistry, sourceURL string, data []byte, expectedID, seedFile string, visiting, done map[string]bool) (string, error) {
	if len(visiting) >= 16 || len(done) >= 64 {
		return "", fmt.Errorf("rule inheritance exceeds limits")
	}
	pack, err := decodeRulePack(data)
	if err != nil {
		return "", err
	}
	if visiting[sourceURL] || visiting[pack.UpdateURL] {
		return "", fmt.Errorf("rule inheritance cycle at %s", pack.ID)
	}
	if done[sourceURL] {
		return "", nil
	}
	visiting[sourceURL] = true
	defer delete(visiting, sourceURL)
	for _, extension := range pack.Extends {
		parent := extension.remoteURL()
		if visiting[parent] {
			return "", fmt.Errorf("rule inheritance cycle at %s", parent)
		}
		if done[parent] {
			continue
		}
		pinned := false
		for _, source := range registry.Sources {
			if (source.URL == parent || source.UpdateURL == parent) && source.Pinned {
				pinned = true
				break
			}
		}
		if pinned {
			continue
		}
		parentData, parentSeed, err := store.inheritedRulePackData(ctx, *registry, extension, seedFile)
		if err != nil {
			return "", fmt.Errorf("inherited source %s: %w", parent, err)
		}
		if _, err := store.stageTree(ctx, registry, parent, parentData, "", parentSeed, visiting, done); err != nil {
			return "", err
		}
	}
	message, err := store.stage(registry, sourceURL, data, expectedID)
	if err == nil {
		done[sourceURL] = true
		done[pack.UpdateURL] = true
	}
	return message, err
}

func (registry rulePackRegistry) disabled(namespace string) bool {
	return containsString(registry.DisabledNamespaces, namespace)
}
