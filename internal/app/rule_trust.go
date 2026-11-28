package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/term"
)

type rulePackResolver struct {
	owner string
	spec  resolverSpec
}

func (store rulePackStore) confirmTrust(registry *rulePackRegistry, out io.Writer, trust, trustResolvers bool) error {
	var pending []int
	var executable []int
	packs := make(map[int]rulePack)
	paths := make(map[int]string)
	for i, source := range registry.Sources {
		pack, path, err := store.readRevision(source.ID, source.Current)
		if err != nil {
			return err
		}
		packs[i], paths[i] = pack, path
		needsExecutionConsent := len(pack.resolvers) > 0 && !source.Current.ResolversTrusted
		if needsExecutionConsent {
			executable = append(executable, i)
		}
		officialURL := map[string]string{"official": officialRulePackURL, "macos": macosRulePackURL}[source.ID]
		if officialURL != "" && source.URL == officialURL && source.UpdateURL == officialURL && !needsExecutionConsent {
			registry.Sources[i].Trusted = true
			continue
		}
		if !source.Trusted || needsExecutionConsent {
			pending = append(pending, i)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	if len(executable) > 0 {
		fmt.Fprintln(out, tr("安装这些规则包需要分别确认来源和 resolver/hook 执行授权。"))
	} else {
		fmt.Fprintln(out, tr("规则可改变扫描范围、展示信息和清理候选。删除仍由你在列表中选择执行。"))
	}
	fmt.Fprintln(out, tr("来源信任沿用于后续版本；新增来源、更换更新 URL 或安装含 resolver/hook 的新快照会再次询问。"))
	for _, i := range pending {
		source := registry.Sources[i]
		pack, path := packs[i], paths[i]
		fmt.Fprintf(out, "\nnamespace: %s\nversion: %s\nsource: %s\nupdate_url: %s\n", pack.ID, pack.Version, safeText(source.URL), safeText(pack.UpdateURL))
		if description := pack.Description.text(); description != "" {
			fmt.Fprintln(out, safeText(description))
		}
		for _, parent := range pack.Extends {
			fmt.Fprintf(out, "extends: %s", safeText(parent.locator()))
			if parent.remoteURL() != "" && parent.localPath() != "" {
				fmt.Fprintf(out, " (path: %s)", safeText(parent.localPath()))
			}
			if parent.Namespace != nil {
				fmt.Fprintf(out, " (namespace: %s)", safeText(*parent.Namespace))
			}
			fmt.Fprintln(out)
		}
		_, presets, err := decodeConfig(pack.Config, store.root)
		if err != nil {
			return err
		}
		for i := range presets {
			presets[i].ID = "rule:" + presets[i].ID + "@" + pack.ID
		}
		printAppPresets(out, presets)
		fmt.Fprintf(out, "  %s: %s\n", tr("完整规则快照"), safeText(path))
	}
	if len(executable) > 0 {
		fmt.Fprintln(out, tr("这些规则包包含可执行 resolver/hook，会以你的用户权限运行，可读写文件或访问网络。安装和列出规则不会执行；resolver 可在查询时执行，hook 可在移入废纸篓或撤回时执行。"))
		for _, i := range executable {
			source, pack := registry.Sources[i], packs[i]
			fmt.Fprintf(out, "\nnamespace: %s\nversion: %s\nsource: %s\nsha256: %s\n", pack.ID, pack.Version, safeText(source.URL), source.Current.SHA256)
			fmt.Fprintf(out, "  cwd: %s\n", safeText(filepath.Dir(paths[i])))
			for _, resolver := range pack.resolvers {
				command, _ := json.Marshal(resolver.spec.Command)
				timeout := resolver.spec.TimeoutMS
				if timeout == 0 {
					timeout = 3000
				}
				fmt.Fprintf(out, "  %s\n    command: %s\n    timeout_ms: %d\n", safeText(resolver.owner), command, timeout)
			}
		}
	}
	// Share one buffered reader across both prompts: a pipe may deliver both
	// answers in the first read, and discarding that reader loses the second.
	var reader *bufio.Reader
	if !trust || len(executable) > 0 && !trustResolvers {
		input := store.input
		if input == nil {
			if term.IsTerminal(os.Stdin.Fd()) {
				input = os.Stdin
			} else {
				tty, err := os.Open("/dev/tty")
				if err != nil {
					if len(executable) > 0 {
						return fmt.Errorf("resolver confirmation needs a terminal; review the sources and commands, then rerun with --trust --trust-resolvers to consent explicitly")
					}
					return fmt.Errorf("trust confirmation needs a terminal; review the sources, then rerun with --trust to consent explicitly")
				}
				defer tty.Close()
				input = tty
			}
		}
		reader = bufio.NewReader(input)
	}
	if !trust {
		if err := confirmRuleTrust(reader, out, tr("是否信任以上来源并安装？[y/N] ")); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(out, tr("已通过 --trust 明确信任以上来源。"))
	}
	if len(executable) > 0 {
		if !trustResolvers {
			if err := confirmRuleTrust(reader, out, tr("是否另外允许以上快照执行这些 resolver/hook？[y/N] ")); err != nil {
				return err
			}
		} else {
			fmt.Fprintln(out, tr("已通过 --trust-resolvers 明确允许以上快照执行 resolver/hook。"))
		}
	}
	for _, i := range pending {
		registry.Sources[i].Trusted = true
	}
	for _, i := range executable {
		source := &registry.Sources[i]
		source.Current.ResolversTrusted = true
		for j := range source.History {
			if source.History[j].SHA256 == source.Current.SHA256 {
				source.History[j].ResolversTrusted = true
			}
		}
	}
	return nil
}

func confirmRuleTrust(reader *bufio.Reader, out io.Writer, prompt string) error {
	fmt.Fprint(out, prompt)
	answer, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return err
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	if answer != "y" && answer != "yes" {
		return fmt.Errorf("rule installation cancelled; active rules preserved")
	}
	return nil
}
