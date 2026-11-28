package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type collectedFile struct {
	source      string
	destination string
	size        int64
	directory   bool
}

type collectResult struct {
	destination string
	moved       []collectedFile
	missing     []string
	failures    []fileFailure
	items       []movedFile
}

func collectionMessage(file collectedFile) string {
	name := filepath.Base(file.source)
	if file.directory {
		name = compactHomePath(file.source) + "/"
	}
	return fmt.Sprintf(tr("%s 已收集到 %s"), safeText(name), safeText(file.destination))
}

func resolveCollectPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("%s", tr("-c / --collect 需要一个收集目录"))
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
	if _, err := os.Stat(path); err == nil {
		return canonicalDirectory(path)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return path, nil
}

func defaultCollectPath(startedAt time.Time) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Desktop", "collect_"+startedAt.Format("20060102.150405")), nil
}

func prepareCollectDirectory(path string, startedAt time.Time) (string, bool, error) {
	if path == "" {
		var err error
		path, err = defaultCollectPath(startedAt)
		if err != nil {
			return "", false, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", false, err
	}
	err := os.Mkdir(path, 0o755)
	created := err == nil
	if err != nil && !os.IsExist(err) {
		return "", false, err
	}
	directory, err := canonicalDirectory(path)
	return directory, created, err
}

func moveIntoCollection(source, directory string) (string, error) {
	name := filepath.Base(source)
	if filepath.Clean(source) == filepath.Join(directory, name) {
		return "", fmt.Errorf("%s", tr("文件已在收集目录中"))
	}
	if relative, err := filepath.Rel(source, directory); err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s", tr("收集目录不能位于待收集目录内"))
	}
	extension := filepath.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	if stem == "" {
		stem, extension = name, ""
	}
	for suffix := 0; ; suffix++ {
		candidate := name
		if suffix > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, suffix, extension)
		}
		destination := filepath.Join(directory, candidate)
		if _, err := os.Lstat(destination); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return "", err
		}
		// Foundation refuses replacement, including a concurrent name collision.
		err := systemMoveFile(source, destination)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return destination, err
	}
}

func collectFiles(files []fileEntry, destination string, startedAt time.Time) collectResult {
	var result collectResult
	var directoryErr error
	prepared := false
	created := false
	for _, file := range files {
		info, err := validateForMove(file)
		var size int64
		if err == nil {
			size, err = moveEntrySize(file, info)
		}
		if err == nil {
			if !prepared {
				result.destination, created, directoryErr = prepareCollectDirectory(destination, startedAt)
				prepared = true
			}
			err = directoryErr
			if err == nil {
				var movedTo string
				movedTo, err = moveIntoCollection(file.path, result.destination)
				if err == nil {
					result.moved = append(result.moved, collectedFile{source: file.path, destination: movedTo, size: size, directory: info.IsDir()})
					storedInfo, _ := os.Lstat(movedTo)
					result.items = append(result.items, movedFile{path: file.path, storedPath: movedTo, size: size, info: storedInfo, entry: file, kind: collectMove})
					continue
				}
			}
		}
		failure := fileFailure{file.path, err}
		if failure.isMissing() {
			result.missing = append(result.missing, file.path)
		} else {
			result.failures = append(result.failures, failure)
		}
	}
	if created && len(result.moved) == 0 {
		// Remove only our new, empty directory when every move failed.
		if err := os.Remove(result.destination); err == nil {
			result.destination = ""
		}
	}
	return result
}

func (m model) collectSelection() (tea.Model, tea.Cmd) {
	if m.scanning && !m.canInterruptScan() {
		m.status = tr("扫描结束后可收集文件；Esc 可取消扫描")
		return m, nil
	}
	if m.selectionWorking {
		m.status = tr("正在准备选择，请稍候…")
		return m, nil
	}
	if m.rows != nil {
		command := m.beginRowOperation(collectMove, nil)
		return m, command
	}
	files := m.trashTargets()
	if len(files) == 0 {
		return m, nil
	}
	destination := m.collectPath
	startedAt := m.opts.startedAt
	m.collecting = true
	m.status, m.statusErr = fmt.Sprintf(tr("正在收集 %s…"), entryCountLabel(len(files), containsDirectories(files))), false
	command := m.scheduleFileOperation(func() tea.Msg { return collectFiles(files, destination, startedAt) })
	return m, command
}

func (m *model) applyCollectResult(result collectResult) {
	m.collecting = false
	if result.destination != "" {
		m.collectPath = result.destination
	}
	moved := make(map[string]collectedFile, len(result.moved))
	paths := append([]string(nil), result.missing...)
	var bytes int64
	count := 0
	directories := false
	undoByPath := make(map[string]movedFile, len(result.items))
	for _, item := range result.items {
		undoByPath[item.path] = item
	}
	var undo []movedFile
	for _, file := range result.moved {
		paths = append(paths, file.source)
		moved[file.source] = file
	}
	for _, file := range m.pruneFiles(paths) {
		if collected, ok := moved[file.path]; ok {
			directories = directories || collected.directory
			bytes += collected.size
			count++
			m.collectedFiles = append(m.collectedFiles, collected)
			if collected.directory {
				m.collectedDirectories++
			}
			if m.rows != nil && len(m.collectedFiles) > 128 {
				m.collectedFiles = append([]collectedFile(nil), m.collectedFiles[len(m.collectedFiles)-128:]...)
			}
			if item, ok := undoByPath[file.path]; ok {
				undo = append(undo, item)
			}
		}
	}
	m.collectedCount += count
	m.collectedBytes += bytes
	m.pushUndo(undo)
	m.status = fmt.Sprintf(tr("已收集 %s · %s · %s"), entryCountLabel(count, directories), formatBytes(bytes), m.collectPath)
	if count > 0 {
		m.status = collectionMessage(m.collectedFiles[len(m.collectedFiles)-1])
		if count > 1 {
			m.status += fmt.Sprintf(tr(" · 共 %s · %s"), entryCountLabel(count, directories), formatBytes(bytes))
		}
	}
	m.statusErr = len(result.failures) > 0
	if m.statusErr {
		failure := result.failures[0]
		m.status = fmt.Sprintf(tr("已收集 %d 个，失败 %d 个 · %s：%v"), count, len(result.failures), m.operationName(failure.path), failure.err)
	}
	m.showMissingNotice(result.missing, count)
	m.statusNotice = true
}

func omitCollectedFiles(result scanResult, directory string, roots ...string) scanResult {
	if directory == "" {
		return result
	}
	kept := result.files[:0]
	excludeTree := false
	for _, root := range roots {
		if directory != root && pathWithinDirectory(directory, root) {
			excludeTree = true
			break
		}
	}
	result.bytes = 0
	for _, file := range result.files {
		if filepath.Dir(file.path) != directory && !(excludeTree && pathWithinDirectory(file.path, directory)) {
			kept = append(kept, file)
			result.bytes += file.size
		}
	}
	result.files = kept
	return result
}
