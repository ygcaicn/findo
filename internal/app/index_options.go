package app

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const indexAuto = "auto"

type indexRequest struct {
	path     string
	meta     indexMetadata
	queryKey string
	existing bool
}

func absoluteIndexPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" || strings.ContainsRune(path, 0) {
		return "", fmt.Errorf("invalid index path")
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(path, "~"), "/"))
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	ancestor, suffix := path, ""
	for {
		if resolved, err := filepath.EvalSymlinks(ancestor); err == nil {
			path = filepath.Join(resolved, suffix)
			break
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			break
		}
		suffix = filepath.Join(filepath.Base(ancestor), suffix)
		ancestor = parent
	}
	return path, nil
}

func splitIndexInputs(values, arguments []string) ([]indexRequest, []string, []scanTarget, bool, error) {
	var paths, roots []string
	automatic := false
	for _, value := range values {
		if value == indexAuto {
			automatic = true
		} else {
			paths = append(paths, value)
		}
	}
	for _, argument := range arguments {
		info, err := os.Stat(argument)
		if strings.EqualFold(filepath.Ext(argument), ".fo") && (err != nil || !info.IsDir()) {
			paths = append(paths, argument)
		} else {
			roots = append(roots, argument)
		}
	}
	var requests []indexRequest
	var loadedRoots []scanTarget
	seen := map[string]bool{}
	for _, value := range paths {
		path, err := absoluteIndexPath(value)
		if err != nil {
			return nil, nil, nil, false, err
		}
		if seen[path] {
			continue
		}
		seen[path] = true
		request := indexRequest{path: path}
		meta, err := indexHeader(path)
		if err == nil {
			request.existing, request.meta = true, meta
			for _, root := range meta.Roots {
				loadedRoots = append(loadedRoots, scanTarget{root: root.Path, findRoot: root.Path})
			}
		} else if !os.IsNotExist(err) {
			return nil, nil, nil, false, fmt.Errorf("%s: %w", path, err)
		}
		requests = append(requests, request)
	}
	return requests, roots, loadedRoots, automatic, nil
}

func defaultIndexPath(root string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(filepath.Clean(root)))
	return absoluteIndexPath(filepath.Join(cache, "findo", "indexes", fmt.Sprintf("%x.fo", hash[:12])))
}

func configureIndexOptions(opts *options, requests []indexRequest, automatic bool, supplied []string, originalArgs []string) error {
	if len(requests) == 0 && !automatic {
		return nil
	}
	if opts.indexKind == indexQuery {
		return configureQueryIndexOptions(opts, requests, automatic, originalArgs)
	}
	var candidates []string
	for _, target := range opts.targets {
		candidates = append(candidates, target.root)
	}
	if len(candidates) == 0 {
		for _, target := range opts.plan.roots {
			candidates = append(candidates, target.root)
		}
	}
	slices.Sort(candidates)
	candidates = slices.Compact(candidates)
	var minimal []string
	for _, root := range candidates {
		covered := false
		for _, parent := range minimal {
			if pathWithinDirectory(root, parent) {
				covered = true
				break
			}
		}
		if !covered {
			minimal = append(minimal, root)
		}
	}
	if automatic {
		for _, root := range minimal {
			path, err := defaultIndexPath(root)
			if err != nil {
				return err
			}
			request := indexRequest{path: path}
			meta, err := indexHeader(path)
			if err == nil {
				request.meta, request.existing = meta, true
			} else if !os.IsNotExist(err) {
				return fmt.Errorf("%s: %w", path, err)
			}
			if request.existing && meta.kind() != indexRoot {
				return fmt.Errorf(tr("索引类型与参数不符：%s；完整根索引使用 --index-root，查询结果索引使用 --index"), path)
			}
			if request.existing && (len(meta.Roots) != 1 || meta.Roots[0].Path != root) {
				return fmt.Errorf("index root mismatch: %s", path)
			}
			if !request.existing {
				request.meta.Roots = []indexRootMetadata{{Path: root}}
			}
			requests = append(requests, request)
		}
	}
	seen := map[string]bool{}
	var unique []indexRequest
	for _, request := range requests {
		if seen[request.path] {
			continue
		}
		seen[request.path] = true
		request.meta.Kind = indexRoot
		if !request.existing && len(request.meta.Roots) == 0 {
			if len(minimal) == 0 {
				return fmt.Errorf("%s", tr("没有可建立索引的扫描根"))
			}
			for _, root := range minimal {
				request.meta.Roots = append(request.meta.Roots, indexRootMetadata{Path: root})
			}
		}
		unique = append(unique, request)
	}
	var roots []string
	for _, request := range unique {
		for _, root := range request.meta.Roots {
			roots = append(roots, root.Path)
		}
	}
	slices.Sort(roots)
	roots = slices.Compact(roots)
	if len(roots) == 0 {
		return fmt.Errorf("%s", tr("没有可建立索引的扫描根"))
	}
	for _, path := range supplied {
		absolute, err := canonicalDirectory(path)
		if err != nil {
			return err
		}
		covered := false
		for _, root := range roots {
			if pathWithinDirectory(absolute, root) {
				covered = true
				break
			}
		}
		if !covered {
			return fmt.Errorf(tr("目录不在索引根中：%s；请使用新的 .fo 路径或 --index-root"), absolute)
		}
	}
	opts.indexRequests, opts.originalArgs = unique, append([]string(nil), originalArgs...)
	opts.targets = nil
	for _, root := range roots {
		opts.targets = append(opts.targets, scanTarget{root: root, findRoot: root})
	}
	opts.plan.roots = append([]scanTarget(nil), opts.targets...)
	opts.root, opts.findRoot = roots[0], roots[0]
	return nil
}
