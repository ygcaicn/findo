package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
)

// Runtime rows use varints and length-prefixed UTF-8 rather than repeated JSON
// field names. The outer .fo preview is compressed as one small Zstd frame.
func encodeSQLitePayload(value sqliteEntryPayload) ([]byte, error) {
	var buffer bytes.Buffer
	version := byte(1)
	if value.TreeReady {
		version = 2
	}
	for _, rule := range value.Presentation.TemplateRules {
		if rule != "" {
			version = 3
			break
		}
	}
	buffer.WriteByte(version)
	encoder := indexEncoder{writer: &buffer}
	encoder.u(uint64(value.Mode))
	encoder.i(value.RawSize)
	encoder.u(value.Device)
	encoder.u(value.Inode)
	for _, stamp := range value.Times {
		encoder.stamp(stamp, 0)
	}
	view := value.Presentation
	if view.Ready {
		encoder.u(1)
	} else {
		encoder.u(0)
	}
	for _, text := range []string{view.Icon, view.Name, view.Secondary, view.Tip, view.Category, view.Format, view.ProjectName, view.ProjectPath, view.ProjectShort} {
		encoder.text(text)
	}
	for _, text := range view.Templates {
		encoder.text(text)
	}
	for _, values := range [][]string{view.Labels, view.Badges, view.Errors, value.Rules, value.RuleKeys} {
		encoder.u(uint64(len(values)))
		for _, text := range values {
			encoder.text(text)
		}
	}
	keys := make([]string, 0, len(view.Metadata))
	for key := range view.Metadata {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	encoder.u(uint64(len(keys)))
	for _, key := range keys {
		encoder.text(key)
		encoder.text(view.Metadata[key])
	}
	encoder.u(value.Known)
	encoder.u(value.Matched)
	encoder.u(uint64(value.Covered))
	for _, text := range []string{value.Label, value.Project, value.Category, value.ProjectTitle} {
		encoder.text(text)
	}
	if version >= 2 {
		data, err := json.Marshal(value.Tree)
		if err != nil {
			return nil, err
		}
		encoder.text(string(data))
	}
	if version >= 3 {
		for _, rule := range view.TemplateRules {
			encoder.text(rule)
		}
	}
	return buffer.Bytes(), encoder.err
}
func decodeSQLitePayload(data []byte, value *sqliteEntryPayload) error {
	if len(data) == 0 {
		return fmt.Errorf("empty row payload")
	}
	if data[0] != '\x01' && data[0] != '\x02' && data[0] != '\x03' {
		return json.Unmarshal(data, value)
	}
	decoder := indexDecoder{reader: bufio.NewReader(bytes.NewReader(data[1:]))}
	value.Mode = uint32(decoder.u())
	value.RawSize = decoder.i()
	value.Device = decoder.u()
	value.Inode = decoder.u()
	for i := range value.Times {
		value.Times[i] = decoder.stamp(0)
	}
	view := &value.Presentation
	view.Ready = decoder.u() != 0
	for _, target := range []*string{&view.Icon, &view.Name, &view.Secondary, &view.Tip, &view.Category, &view.Format, &view.ProjectName, &view.ProjectPath, &view.ProjectShort} {
		*target = decoder.text()
	}
	for i := range view.Templates {
		view.Templates[i] = decoder.text()
	}
	for _, target := range []*[]string{&view.Labels, &view.Badges, &view.Errors, &value.Rules, &value.RuleKeys} {
		count := decoder.u()
		if count > 4096 {
			return fmt.Errorf("oversized row list")
		}
		if count > 0 {
			*target = make([]string, count)
			for i := range *target {
				(*target)[i] = decoder.text()
			}
		}
	}
	count := decoder.u()
	if count > 4096 {
		return fmt.Errorf("oversized row metadata")
	}
	if count > 0 {
		view.Metadata = make(map[string]string, count)
		for i := uint64(0); i < count; i++ {
			key := decoder.text()
			view.Metadata[key] = decoder.text()
		}
	}
	value.Known = decoder.u()
	value.Matched = decoder.u()
	value.Covered = int(decoder.u())
	for _, target := range []*string{&value.Label, &value.Project, &value.Category, &value.ProjectTitle} {
		*target = decoder.text()
	}
	if data[0] >= '\x02' {
		value.TreeReady = true
		if err := json.Unmarshal([]byte(decoder.text()), &value.Tree); err != nil {
			return err
		}
	}
	if data[0] >= '\x03' {
		for i := range view.TemplateRules {
			view.TemplateRules[i] = decoder.text()
		}
	}
	if decoder.err != nil {
		return decoder.err
	}
	if _, err := decoder.reader.ReadByte(); err != io.EOF {
		return fmt.Errorf("trailing row payload")
	}
	return nil
}
