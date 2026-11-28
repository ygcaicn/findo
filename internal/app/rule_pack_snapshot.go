package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
)

// URL is the subscription identity; path locates an optional bundled snapshot.
// A local path is resolved only when the caller supplied a local declaring file.
func (store rulePackStore) inheritedRulePackData(ctx context.Context, registry rulePackRegistry, extension ruleExtension, declaringFile string) ([]byte, string, error) {
	sourceURL := extension.remoteURL()
	if extension.localPath() == "" {
		data, err := store.download(ctx, sourceURL)
		return data, "", err
	}
	var seedFile string
	var err error
	if declaringFile != "" {
		seedFile, err = extension.resolvePath(declaringFile)
		if err != nil {
			return nil, "", err
		}
	}
	var current *rulePackSource
	downloadURL := sourceURL
	expectedID := ""
	for i := range registry.Sources {
		source := &registry.Sources[i]
		if source.URL == sourceURL || source.UpdateURL == sourceURL {
			current, downloadURL, expectedID = source, source.UpdateURL, source.ID
			break
		}
	}
	var best []byte
	var bestPack rulePack
	consider := func(data []byte, pack rulePack) error {
		if expectedID != "" && pack.ID != expectedID {
			return fmt.Errorf("inherited source %s changed namespace from %s to %s", sourceURL, expectedID, pack.ID)
		}
		expectedID = pack.ID
		if best != nil {
			order, err := compareRulePackVersions(pack.Version, bestPack.Version)
			if err != nil {
				return err
			}
			if order == 0 && !bytes.Equal(data, best) {
				return fmt.Errorf("%s version %s has inconsistent snapshot content", pack.ID, pack.Version)
			}
			if order <= 0 {
				return nil
			}
		}
		best, bestPack = data, pack
		return nil
	}
	if seedFile != "" {
		data, err := readRulePackFile(seedFile)
		if err == nil {
			pack, err := decodeRulePack(data)
			if err != nil {
				return nil, "", fmt.Errorf("%s: %w", seedFile, err)
			}
			if err := consider(data, pack); err != nil {
				return nil, "", err
			}
		} else if !os.IsNotExist(err) {
			return nil, "", err
		}
	}
	if current != nil {
		pack, path, err := store.readRevision(current.ID, current.Current)
		if err != nil {
			return nil, "", err
		}
		data, err := readRulePackFile(path)
		if err != nil {
			return nil, "", err
		}
		if err := consider(data, pack); err != nil {
			return nil, "", err
		}
	}
	data, downloadErr := store.download(ctx, downloadURL)
	if downloadErr == nil {
		pack, err := decodeRulePack(data)
		if err != nil {
			downloadErr = err
		} else if err := consider(data, pack); err != nil {
			return nil, "", err
		}
	}
	if best == nil {
		return nil, "", downloadErr
	}
	return best, seedFile, nil
}
