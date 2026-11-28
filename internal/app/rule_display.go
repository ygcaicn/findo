package app

import "encoding/json"

// Preserve every translation through normalization and installed snapshots.
// Pointer fields keep programmatic rules and plain-string configurations compatible.
func (display *displaySpec) UnmarshalJSON(data []byte) error {
	type plain displaySpec
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	translations := map[string]ruleDescription{}
	for _, key := range []string{"name", "fallback", "secondary", "tip"} {
		if raw, ok := fields[key]; ok && string(raw) != "null" {
			var text ruleDescription
			if err := json.Unmarshal(raw, &text); err != nil {
				return err
			}
			translations[key] = text
			fields[key], _ = json.Marshal(text.text())
		}
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	var value plain
	if err := json.Unmarshal(encoded, &value); err != nil {
		return err
	}
	*display = displaySpec(value)
	display.translations = translations
	return nil
}

func (display displaySpec) MarshalJSON() ([]byte, error) {
	type plain displaySpec
	data, err := json.Marshal(plain(display))
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	for key, text := range display.translations {
		if _, plain := text[""]; plain && len(text) == 1 {
			fields[key], _ = json.Marshal(text[""])
		} else {
			fields[key], _ = json.Marshal(text)
		}
	}
	return json.Marshal(fields)
}

func (display displaySpec) localized() displaySpec {
	for key, target := range map[string]**string{"name": &display.Name, "fallback": &display.Fallback, "secondary": &display.Secondary, "tip": &display.Tip} {
		if text, ok := display.translations[key]; ok {
			*target = textValue(safeText(text.text()))
		}
	}
	return display
}

func (display displaySpec) templates() []*string {
	values := []*string{display.Name, display.Fallback, display.Secondary, display.Tip}
	for _, translations := range display.translations {
		for _, text := range translations {
			values = append(values, textValue(text))
		}
	}
	return values
}

func (aggregate *aggregateSpec) UnmarshalJSON(data []byte) error {
	var value struct {
		ID   string          `json:"id"`
		Name ruleDescription `json:"name"`
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*aggregate = aggregateSpec{ID: value.ID, Name: value.Name.text(), translations: value.Name}
	return nil
}
func (aggregate aggregateSpec) MarshalJSON() ([]byte, error) {
	var name any = aggregate.Name
	if len(aggregate.translations) > 0 {
		if text, plain := aggregate.translations[""]; plain && len(aggregate.translations) == 1 {
			name = text
		} else {
			name = aggregate.translations
		}
	}
	return json.Marshal(struct {
		ID   string `json:"id"`
		Name any    `json:"name,omitempty"`
	}{aggregate.ID, name})
}
func (aggregate aggregateSpec) name() string {
	if len(aggregate.translations) > 0 {
		return aggregate.translations.text()
	}
	return aggregate.Name
}
