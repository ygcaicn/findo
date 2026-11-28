package app

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/x/term"
)

func (store rulePackStore) confirmTrust(registry *rulePackRegistry, out io.Writer, trust bool) error {
	var pending []int
	for i, source := range registry.Sources {
		if source.ID == "official" && source.URL == officialRulePackURL && source.UpdateURL == officialRulePackURL {
			registry.Sources[i].Trusted = true
			continue
		}
		if !source.Trusted {
			pending = append(pending, i)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	fmt.Fprintln(out, tr("规则可改变扫描范围、展示信息和清理候选。删除仍由你在列表中选择执行。"))
	fmt.Fprintln(out, tr("信任将用于该来源后续版本；新增继承来源或更换更新 URL 会再次询问。远程规则不允许执行 resolver。"))
	for _, i := range pending {
		source := registry.Sources[i]
		pack, path, err := store.readRevision(source.ID, source.Current)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "\nnamespace: %s\nversion: %s\nsource: %s\nupdate_url: %s\n", pack.ID, pack.Version, safeText(source.URL), safeText(pack.UpdateURL))
		if description := pack.Description.text(); description != "" {
			fmt.Fprintln(out, safeText(description))
		}
		for _, parent := range pack.Extends {
			fmt.Fprintf(out, "extends: %s\n", safeText(parent))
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
	if !trust {
		input := store.input
		if input == nil {
			if term.IsTerminal(os.Stdin.Fd()) {
				input = os.Stdin
			} else {
				tty, err := os.Open("/dev/tty")
				if err != nil {
					return fmt.Errorf("trust confirmation needs a terminal; review the sources, then rerun with --trust to consent explicitly")
				}
				defer tty.Close()
				input = tty
			}
		}
		fmt.Fprint(out, tr("是否信任以上来源并安装？[y/N] "))
		answer, err := bufio.NewReader(input).ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		answer = strings.ToLower(strings.TrimSpace(answer))
		if answer != "y" && answer != "yes" {
			return fmt.Errorf("rule installation cancelled; active rules preserved")
		}
	} else {
		fmt.Fprintln(out, tr("已通过 --trust 明确信任以上来源。"))
	}
	for _, i := range pending {
		registry.Sources[i].Trusted = true
	}
	return nil
}
