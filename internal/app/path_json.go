package app

import (
	"encoding/json"
	"unicode/utf8"
)

// Keep ordinary paths readable and encode arbitrary filesystem bytes without
// JSON's silent replacement of invalid UTF-8. Readers also accept old strings.
type jsonPath string

func (path jsonPath) MarshalJSON() ([]byte, error) {
	if utf8.ValidString(string(path)) {
		return json.Marshal(string(path))
	}
	return json.Marshal(struct {
		Bytes []byte `json:"bytes"`
	}{[]byte(path)})
}
func (path *jsonPath) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var value string
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
		*path = jsonPath(value)
		return nil
	}
	var value struct {
		Bytes []byte `json:"bytes"`
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*path = jsonPath(value.Bytes)
	return nil
}

func (root indexRootMetadata) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Path   jsonPath `json:"path"`
		Volume string   `json:"volume,omitempty"`
	}{jsonPath(root.Path), root.Volume})
}
func (root *indexRootMetadata) UnmarshalJSON(data []byte) error {
	var value struct {
		Path   jsonPath `json:"path"`
		Volume string   `json:"volume"`
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	root.Path, root.Volume = string(value.Path), value.Volume
	return nil
}
