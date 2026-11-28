package app

import (
	"encoding/json"
	"sort"
)

// Descriptions may be a string or a small language-to-text mapping.
type ruleDescription map[string]string

func (description *ruleDescription) UnmarshalJSON(data []byte) error {
	var plain string
	if err := json.Unmarshal(data, &plain); err == nil {
		*description = ruleDescription{"": plain}
		return nil
	}
	var translations map[string]string
	if err := json.Unmarshal(data, &translations); err != nil {
		return err
	}
	*description = translations
	return nil
}
func (description ruleDescription) text() string {
	for _, code := range []string{language(), "", "en", "zh-CN", "zh-TW"} {
		if text := description[code]; text != "" {
			return text
		}
	}
	var codes []string
	for code := range description {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	for _, code := range codes {
		if description[code] != "" {
			return description[code]
		}
	}
	return ""
}
