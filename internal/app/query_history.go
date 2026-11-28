package app

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
)

func loadQueryHistory(previewPath string) []string {
	if previewPath == "" {
		return nil
	}
	file, err := os.Open(filepath.Join(filepath.Dir(previewPath), "query-history.json"))
	if err != nil {
		return nil
	}
	defer file.Close()
	var history []string
	if json.NewDecoder(io.LimitReader(file, 4<<20)).Decode(&history) != nil {
		return nil
	}
	if len(history) > 100 {
		history = history[len(history)-100:]
	}
	var valid []string
	for _, query := range history {
		if query != "" && len([]rune(query)) <= 8192 {
			valid = append(valid, safeSearchInput(query))
		}
	}
	return valid
}
func saveQueryHistory(previewPath string, history []string) error {
	if previewPath == "" {
		return nil
	}
	directory := filepath.Dir(previewPath)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(directory, ".query-history-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := json.NewEncoder(file).Encode(history); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(directory, "query-history.json"))
}
