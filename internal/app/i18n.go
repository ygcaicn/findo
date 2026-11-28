package app

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

//go:embed locales/*.json
var localeFiles embed.FS
var languageState atomic.Value
var translations struct {
	sync.Once
	en, traditional map[string]string
}
var systemLanguage struct {
	sync.Once
	value string
}

func language() string {
	if value := languageState.Load(); value != nil {
		return value.(string)
	}
	return "zh-CN"
}
func tr(message string) string {
	selected := language()
	if selected == "zh-CN" {
		return message
	}
	translations.Do(func() {
		translations.en = map[string]string{}
		translations.traditional = map[string]string{}
		data, _ := localeFiles.ReadFile("locales/en.json")
		_ = json.Unmarshal(data, &translations.en)
		data, _ = localeFiles.ReadFile("locales/zh-TW.json")
		_ = json.Unmarshal(data, &translations.traditional)
	})
	catalog := translations.en
	if selected == "zh-TW" {
		catalog = translations.traditional
	}
	if value, ok := catalog[message]; ok {
		return value
	}
	return message
}
func normalizedLanguage(value string) (string, bool) {
	value = strings.ToLower(strings.ReplaceAll(value, "_", "-"))
	value = strings.Split(value, ".")[0]
	switch {
	case value == "en" || strings.HasPrefix(value, "en-"):
		return "en", true
	case value == "zh-tw" || value == "zh-hk" || value == "zh-mo" || strings.Contains(value, "hant"):
		return "zh-TW", true
	case value == "zh" || strings.HasPrefix(value, "zh-"):
		return "zh-CN", true
	}
	return "", false
}
func preferredLanguage() string {
	for _, key := range []string{"FINDO_LANG", "LC_ALL", "LC_MESSAGES"} {
		if value := os.Getenv(key); value != "" {
			if selected, ok := normalizedLanguage(value); ok {
				return selected
			}
		}
	}
	systemLanguage.Do(func() {
		if runtime.GOOS == "darwin" {
			output, err := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLanguages").Output()
			if err == nil {
				for _, value := range regexp.MustCompile("[A-Za-z]{2,3}(?:[-_][A-Za-z0-9]+)*").FindAllString(string(output), -1) {
					if selected, ok := normalizedLanguage(value); ok {
						systemLanguage.value = selected
						return
					}
				}
			}
		}
	})
	if systemLanguage.value != "" {
		return systemLanguage.value
	}
	if selected, ok := normalizedLanguage(os.Getenv("LANG")); ok {
		return selected
	}
	return "en"
}
func setLanguage(requested string) error {
	if requested == "" || requested == "auto" {
		languageState.Store(preferredLanguage())
		return nil
	}
	if selected, ok := normalizedLanguage(requested); ok {
		languageState.Store(selected)
		return nil
	}
	return fmt.Errorf("%s", tr("不支持语言；使用 auto、en、zh-CN 或 zh-TW"))
}

// appArgs have already had native find values separated. Consume other app
// values as units so a query containing the literal --lang cannot set locale.
func languageOption(args []string) string {
	selected := "auto"
	for index := 0; index < len(args); index++ {
		value := args[index]
		if value == "--" {
			break
		}
		if strings.HasPrefix(value, "--lang=") {
			selected = strings.TrimPrefix(value, "--lang=")
			continue
		}
		if value == "--lang" && index+1 < len(args) {
			index++
			selected = args[index]
			continue
		}
		switch value {
		case "-q", "--query", "-c", "--collect", "--rules-file", "--icons", "--max-memory":
			index++
		}
	}
	return selected
}
func localizeBuiltinPresets(presets []appPreset) {
	for index := range presets {
		presets[index].Name = tr(presets[index].Name)
		for ruleIndex := range presets[index].Rules {
			presets[index].Rules[ruleIndex].Name = tr(presets[index].Rules[ruleIndex].Name)
		}
	}
}
