package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
)

func readRulePackFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, maxRulePackBytes+1))
}

// Installers refresh the online pack and use their bundled snapshot as an
// offline fallback. The newest installed, bundled or downloaded version wins.
func (store rulePackStore) prepareOfficial(ctx context.Context, registry *rulePackRegistry, seedFile string, unpin bool) (string, error) {
	sourceURL, updateURL := officialRulePackURL, officialRulePackURL
	var current *rulePackSource
	for i := range registry.Sources {
		if registry.Sources[i].ID != "official" {
			continue
		}
		current = &registry.Sources[i]
		sourceURL, updateURL = current.URL, current.UpdateURL
		if current.Pinned && !unpin {
			return fmt.Sprintf("official %s (pinned)", current.Current.Version), nil
		}
		if unpin {
			current.Pinned = false
		}
		break
	}
	var best []byte
	var bestPack rulePack
	if seedFile != "" {
		data, err := readRulePackFile(seedFile)
		if err != nil {
			return "", err
		}
		pack, err := decodeRulePack(data)
		if err != nil {
			return "", err
		}
		if pack.ID != "official" || pack.UpdateURL != officialRulePackURL {
			return "", fmt.Errorf("installer snapshot must contain the official rule source")
		}
		best, bestPack = data, pack
	}
	downloaded, downloadErr := store.download(ctx, updateURL)
	if downloadErr == nil {
		available, err := decodeRulePack(downloaded)
		if err == nil && available.ID != "official" {
			err = fmt.Errorf("official source changed namespace")
		}
		if err != nil {
			downloadErr = err
		} else if best == nil {
			best, bestPack = downloaded, available
		} else {
			order, err := compareRulePackVersions(available.Version, bestPack.Version)
			if err != nil {
				return "", err
			}
			if order == 0 && sha256.Sum256(downloaded) != sha256.Sum256(best) {
				return "", fmt.Errorf("official version %s has inconsistent online and bundled content", available.Version)
			}
			if order > 0 {
				best, bestPack = downloaded, available
			}
		}
	}
	if downloadErr != nil && best == nil {
		return "", downloadErr
	}
	if current != nil {
		order, err := compareRulePackVersions(current.Current.Version, bestPack.Version)
		if err != nil {
			return "", err
		}
		if order > 0 {
			return fmt.Sprintf("official %s (newer cached version)", current.Current.Version), nil
		}
	}
	message, err := store.stageTree(ctx, registry, sourceURL, best, "official", seedFile, map[string]bool{}, map[string]bool{})
	if err == nil && downloadErr != nil {
		message += " (bundled snapshot)"
	}
	return message, err
}
