package app

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/pflag"
)

func runRuleCommand(args []string, out io.Writer) error {
	store, err := newRulePackStore()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return store.runCommand(ctx, args, out)
}
func (store rulePackStore) runCommand(ctx context.Context, args []string, out io.Writer) error {
	_ = setLanguage("auto")
	action := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	flags := pflag.NewFlagSet("findo rule", pflag.ContinueOnError)
	flags.SetOutput(out)
	var help, unpin, ifMissing, trust, trustResolvers bool
	var lang, seedFile string
	var ruleFiles []string
	flags.BoolVarP(&help, "help", "h", false, tr("显示帮助"))
	flags.StringVar(&lang, "lang", "auto", tr("界面语言：auto、en、zh-CN 或 zh-TW；默认跟随系统"))
	flags.StringVar(&seedFile, "file", "", tr("从本地规则包初始化 URL 订阅（安装器使用）"))
	flags.BoolVar(&ifMissing, "if-missing", false, tr("仅在尚未订阅该 URL 时安装"))
	flags.BoolVar(&unpin, "unpin", false, tr("解除版本固定并更新"))
	flags.StringArrayVar(&ruleFiles, "rules-file", nil, tr("加载 YAML/JSON 规则和展示配置，可重复；默认读取 ~/.config/findo/rules.yaml"))
	flags.BoolVar(&trust, "trust", false, tr("已审阅并信任新来源；自动化时跳过交互确认"))
	flags.BoolVar(&trustResolvers, "trust-resolvers", false, tr("已审阅并允许规则包执行 resolver/hook；需同时指定 --trust"))
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := setLanguage(lang); err != nil {
		return err
	}
	if help || action == "" {
		fmt.Fprintln(out, "findo rule list\nfindo rule sources\nfindo rule add <url>\nfindo rule del <url>\nfindo rule update [namespace|url] [--unpin]\nfindo rule disable <namespace>\nfindo rule enable <namespace>\nfindo rule history <namespace>\nfindo rule rollback <namespace> <version>")
		fmt.Fprintln(out, tr("规则包独立更新；普通查找只读取本地已安装版本。"))
		flags.PrintDefaults()
		return nil
	}
	parameters := flags.Args()
	valid := false
	switch action {
	case "list", "sources":
		valid = len(parameters) == 0
	case "add", "del", "history", "disable", "enable":
		valid = len(parameters) == 1
	case "update":
		valid = len(parameters) <= 1
	case "rollback":
		valid = len(parameters) == 2
	}
	officialSeedUpdate := action == "update" && len(parameters) == 1 && (parameters[0] == "official" || parameters[0] == officialRulePackURL)
	if !valid || seedFile != "" && action != "add" && !officialSeedUpdate || ifMissing && (action != "add" || seedFile == "") || unpin && action != "update" || trust && action != "add" && action != "update" || trustResolvers && !trust || len(ruleFiles) > 0 && action != "list" {
		return fmt.Errorf("invalid arguments; use findo rule --help")
	}
	if action == "list" {
		return store.list(out, ruleFiles...)
	}
	if action == "sources" {
		return store.listSources(out)
	}
	if action == "history" {
		registry, err := store.readRegistry()
		if err != nil {
			return err
		}
		for _, source := range registry.Sources {
			if source.ID != parameters[0] {
				continue
			}
			for _, revision := range source.History {
				marker := ""
				if revision.SHA256 == source.Current.SHA256 {
					marker = " *"
				}
				fmt.Fprintf(out, "%s%s\t%s\t%s\n", revision.Version, marker, revision.InstalledAt.Format("2006-01-02T15:04:05Z"), revision.SHA256)
			}
			return nil
		}
		return fmt.Errorf("rule pack %q is not installed", parameters[0])
	}
	lock, err := lockIndex(store.registryPath())
	if err != nil {
		return fmt.Errorf("cannot lock rule registry: %w", err)
	}
	defer lock.Close()
	registry, err := store.readRegistry()
	if err != nil {
		return err
	}
	var messages []string
	switch action {
	case "add":
		sourceURL := parameters[0]
		if err := validateRulePackURL(sourceURL); err != nil {
			return err
		}
		for _, source := range registry.Sources {
			if (source.URL == sourceURL || source.UpdateURL == sourceURL) && ifMissing {
				fmt.Fprintf(out, "%s %s (already installed)\n", source.ID, source.Current.Version)
				return nil
			}
		}
		var data []byte
		if seedFile != "" {
			data, err = readRulePackFile(seedFile)
			if err != nil {
				return err
			}
		} else {
			data, err = store.download(ctx, sourceURL)
			if err != nil {
				return err
			}
		}
		expectedID := ""
		if sourceURL == officialRulePackURL {
			expectedID = "official"
		}
		message, err := store.stageTree(ctx, &registry, sourceURL, data, expectedID, seedFile, map[string]bool{}, map[string]bool{})
		if err != nil {
			return err
		}
		messages = append(messages, message)
	case "update":
		installedOfficial := false
		for _, source := range registry.Sources {
			installedOfficial = installedOfficial || source.ID == "official"
		}
		bootstrap := len(registry.Sources) == 0 && len(parameters) == 0 || !installedOfficial && len(parameters) == 1 && (parameters[0] == "official" || parameters[0] == officialRulePackURL)
		if seedFile != "" || bootstrap || len(parameters) == 1 && (parameters[0] == "official" || parameters[0] == officialRulePackURL) {
			message, err := store.prepareOfficial(ctx, &registry, seedFile, unpin)
			if err != nil {
				return err
			}
			messages = append(messages, message)
			break
		}
		selected := len(parameters) == 0
		// Take a copy: inherited sources can extend the registry during staging.
		resolved := map[string]bool{}
		sources := append([]rulePackSource(nil), registry.Sources...)
		for _, source := range sources {
			if len(parameters) > 0 && source.ID != parameters[0] && source.URL != parameters[0] && source.UpdateURL != parameters[0] {
				continue
			}
			selected = true
			if resolved[source.URL] || resolved[source.UpdateURL] {
				continue
			}
			if source.Pinned && !unpin {
				messages = append(messages, fmt.Sprintf("%s %s (pinned)", source.ID, source.Current.Version))
				continue
			}
			if unpin {
				for i := range registry.Sources {
					if registry.Sources[i].ID == source.ID {
						registry.Sources[i].Pinned = false
					}
				}
			}
			data, err := store.download(ctx, source.UpdateURL)
			if err != nil {
				return fmt.Errorf("%s: %w", source.ID, err)
			}
			message, err := store.stageTree(ctx, &registry, source.URL, data, source.ID, "", map[string]bool{}, resolved)
			if err != nil {
				return err
			}
			messages = append(messages, message)
		}
		if !selected {
			return fmt.Errorf("rule pack %q is not installed", parameters[0])
		}
	case "del":
		sourceURL := parameters[0]
		if err := validateRulePackURL(sourceURL); err != nil {
			return err
		}
		found := false
		for i, source := range registry.Sources {
			if source.URL != sourceURL && source.UpdateURL != sourceURL {
				continue
			}
			registry.Sources = append(registry.Sources[:i], registry.Sources[i+1:]...)
			messages = append(messages, fmt.Sprintf("%s (%s)", source.ID, tr("已移除订阅")))
			found = true
			break
		}
		if !found {
			return fmt.Errorf("rule source is not subscribed: %s", sourceURL)
		}
	case "disable", "enable":
		namespace := parameters[0]
		if !validPresetName(namespace) || namespace == "core" {
			return fmt.Errorf("invalid or reserved namespace: %s", namespace)
		}
		known := registry.disabled(namespace)
		for _, source := range registry.Sources {
			known = known || source.ID == namespace
		}
		if !known {
			configuration, err := loadConfigurationWithPacks(nil, store, registry)
			if err != nil {
				return err
			}
			known = configuration.KnownNamespaces[namespace]
		}
		if !known {
			return fmt.Errorf("unknown namespace: %s", namespace)
		}
		if action == "disable" && !registry.disabled(namespace) {
			registry.DisabledNamespaces = append(registry.DisabledNamespaces, namespace)
		}
		if action == "enable" {
			active := registry.DisabledNamespaces[:0]
			for _, disabled := range registry.DisabledNamespaces {
				if disabled != namespace {
					active = append(active, disabled)
				}
			}
			registry.DisabledNamespaces = active
		}
		label := tr("禁用")
		if action == "enable" {
			label = tr("启用")
		}
		messages = append(messages, namespace+" ("+label+")")
	case "rollback":
		found := false
		for i := range registry.Sources {
			source := &registry.Sources[i]
			if source.ID != parameters[0] {
				continue
			}
			for _, revision := range source.History {
				if revision.Version != parameters[1] {
					continue
				}
				pack, _, err := store.readRevision(source.ID, revision)
				if err != nil {
					return err
				}
				source.Current, source.Pinned = revision, true
				source.UpdateURL = pack.UpdateURL
				messages = append(messages, fmt.Sprintf("%s %s (pinned)", source.ID, revision.Version))
				found = true
				break
			}
			break
		}
		if !found {
			return fmt.Errorf("cached rule pack revision not found: %s %s", parameters[0], parameters[1])
		}
	}
	if err := store.validateRegistry(registry); err != nil {
		return fmt.Errorf("rule change rejected; active rules preserved: %w", err)
	}
	if err := store.confirmTrust(&registry, out, trust, trustResolvers); err != nil {
		return err
	}
	if err := store.saveRegistry(registry); err != nil {
		return fmt.Errorf("rule change rejected; active rules preserved: %w", err)
	}
	for _, message := range messages {
		fmt.Fprintln(out, message)
	}
	return nil
}
func (store rulePackStore) list(out io.Writer, ruleFiles ...string) error {
	registry, err := store.readRegistry()
	if err != nil {
		return err
	}
	configuration, err := loadConfigurationWithPacks(ruleFiles, store, registry)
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
	groups := map[string][]appPreset{}
	var order []string
	headers := map[string]string{"core": fmt.Sprintf("core · findo %s", version)}
	for _, source := range registry.Sources {
		origin := source.ID + "@" + source.Current.Version
		headers[origin] = fmt.Sprintf("%s · %s\n%s", source.ID, source.Current.Version, safeText(source.URL))
		if source.UpdateURL != source.URL {
			headers[origin] += "\nupdate_url: " + safeText(source.UpdateURL)
		}
		pack, _, readErr := store.readRevision(source.ID, source.Current)
		if readErr == nil && pack.Description.text() != "" {
			headers[origin] += "\n" + safeText(pack.Description.text())
		}
	}
	for _, preset := range configuration.Presets {
		if preset.treeOwn {
			continue
		}
		origin := configuration.RuleOrigins[preset.ID]
		if preset.treeNode != nil {
			view := preset.treeNode.Spec
			view.ID = preset.ID
			view.Children = nil
			view.treeDefinition = true
			preset = view
		}
		if _, exists := groups[origin]; !exists {
			order = append(order, origin)
		}
		if origin == "core" {
			preset.ID += "@core"
		}
		groups[origin] = append(groups[origin], preset)
	}
	for _, origin := range order {
		header := headers[origin]
		if header == "" {
			header = safeText(origin)
		}
		if description := configuration.FileDescriptions[origin].text(); description != "" {
			header += "\n" + safeText(description)
		}
		fmt.Fprintln(out, header)
		printAppPresets(out, groups[origin])
		fmt.Fprintln(out)
	}
	for _, source := range registry.Sources {
		if !registry.disabled(source.ID) {
			continue
		}
		origin := source.ID + "@" + source.Current.Version
		fmt.Fprintln(out, headers[origin]+" ("+tr("禁用")+")")
		pack, path, err := store.readRevision(source.ID, source.Current)
		if err != nil {
			fmt.Fprintln(out, safeText(err.Error()))
			continue
		}
		_, presets, err := decodeConfig(pack.Config, path)
		if err != nil {
			fmt.Fprintln(out, safeText(err.Error()))
			continue
		}
		for i := range presets {
			presets[i].ID += "@" + pack.ID
		}
		printAppPresets(out, presets)
		fmt.Fprintln(out)
	}
	var disabledPaths []string
	for path := range configuration.DisabledLocalRules {
		disabledPaths = append(disabledPaths, path)
	}
	sort.Strings(disabledPaths)
	for _, path := range disabledPaths {
		fmt.Fprintln(out, safeText(path)+" ("+tr("禁用")+")")
		if description := configuration.FileDescriptions[path].text(); description != "" {
			fmt.Fprintln(out, safeText(description))
		}
		printAppPresets(out, configuration.DisabledLocalRules[path])
		fmt.Fprintln(out)
	}
	return nil
}
func (store rulePackStore) listSources(out io.Writer) error {
	registry, err := store.readRegistry()
	if err != nil {
		return err
	}
	writer := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, tr("namespace\t版本\t状态\t更新 URL"))
	for _, source := range registry.Sources {
		state := tr("跟随更新")
		if source.Pinned {
			state = tr("固定版本")
		}
		enabled := tr("启用")
		if registry.disabled(source.ID) {
			enabled = tr("禁用")
		}
		state = enabled + " / " + state
		locator := source.URL
		if source.UpdateURL != source.URL {
			locator += " -> " + source.UpdateURL
		}
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\n", source.ID, source.Current.Version, state, safeText(locator))
	}
	return writer.Flush()
}
