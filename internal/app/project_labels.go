package app

import "path/filepath"

// Keep the shortest project suffix that distinguishes projects with the same
// name, so a long common workspace prefix doesn't hide their identity.
func uniquePathLabels(paths map[string]bool) map[string]string {
	if len(paths) == 0 {
		return nil
	}
	labels := make(map[string]string, len(paths))
	parents := make(map[string]string, len(paths))
	counts := make(map[string]int, len(paths))
	for path := range paths {
		label := filepath.Base(path)
		labels[path] = label
		parents[path] = filepath.Dir(path)
		counts[label]++
	}
	for {
		changes := map[string]string{}
		for path, label := range labels {
			if counts[label] <= 1 {
				continue
			}
			parent := parents[path]
			if label == path {
				continue
			}
			next := filepath.Join(filepath.Base(parent), label)
			if next == label {
				next = path
			}
			changes[path] = next
		}
		if len(changes) == 0 {
			break
		}
		for path := range changes {
			counts[labels[path]]--
		}
		for path, label := range changes {
			labels[path] = label
			counts[label]++
			parents[path] = filepath.Dir(parents[path])
		}
	}
	return labels
}

func directoryDisplayNames(entries []fileEntry) map[string]string {
	projects, global := make(map[string]bool), make(map[string]bool)
	for _, entry := range entries {
		if !entry.isDirectory() {
			continue
		}
		if entry.project != "" {
			projects[entry.project] = true
		} else {
			global[entry.path] = true
		}
	}
	projectLabels, globalLabels := uniquePathLabels(projects), uniquePathLabels(global)
	labels, counts := make(map[string]string), make(map[string]int)
	for _, entry := range entries {
		if !entry.isDirectory() {
			continue
		}
		label := globalLabels[entry.path] + tr("/ [全局]")
		if entry.project != "" {
			project := projectLabels[entry.project]
			if entry.projectTitle != "" && entry.projectTitle != filepath.Base(entry.project) {
				project = entry.projectTitle + " [" + project + "]"
			}
			name := entry.category
			if pathWithinDirectory(entry.path, entry.project) {
				name, _ = filepath.Rel(entry.project, entry.path)
			}
			label = filepath.Join(project, name) + "/"
		}
		labels[entry.path] = label
		counts[label]++
	}
	for _, entry := range entries {
		if label := labels[entry.path]; counts[label] > 1 {
			labels[entry.path] = label + " [" + entry.name + "]"
		}
	}
	return labels
}
