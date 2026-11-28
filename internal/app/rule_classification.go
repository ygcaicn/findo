package app

import "strings"

func (preset appPreset) inlineClassification() bool {
	return preset.Priority != nil || preset.Category != "" || preset.Labels != nil
}

// Inline declarations enter the same classifier pipeline as explicit bindings.
// The generated IDs cannot collide with user classifier IDs (':' is reserved).
func presentationClassifiers(configuration appConfiguration, catalog *ruleCatalog) map[string]classifierSpec {
	classifiers := make(map[string]classifierSpec, len(configuration.Classifiers))
	for id, spec := range configuration.Classifiers {
		classifiers[id] = spec
	}
	for _, preset := range catalog.presets {
		if preset.treeOwn {
			continue
		}
		spec := preset
		if preset.treeNode != nil {
			spec = preset.treeNode.Spec
		}
		if !spec.inlineClassification() && !(preset.treeNode == nil && !emptyDisplay(spec.Display)) {
			continue
		}
		classifiers["rule:"+preset.ID] = classifierSpec{
			Namespace: preset.Namespace, When: "rule:" + preset.ID,
			Priority: spec.Priority, Category: spec.Category, Labels: spec.Labels, Display: spec.Display,
			user: configuration.RuleOrigins[preset.ID] != "core", inlineRule: preset.ID, inlineNode: preset.treeNode,
		}
	}
	return classifiers
}

// Ordinary entry/project templates use the existing compact payload. Only
// root/capture/selection metadata needs a persisted rule context.
func inlineTemplateRule(spec classifierSpec, template string) string {
	if spec.inlineNode == nil {
		return ""
	}
	if strings.Contains(template, "{root.") || strings.Contains(template, "{capture.") || strings.Contains(template, "{meta.") || strings.Contains(template, "{entry.relative_path}") {
		return spec.inlineNode.ID
	}
	return ""
}

type treePresentationContext struct {
	node, root string
	values     map[string]string
}

func renderPresentationTemplate(file fileEntry, template, rule string, fallback map[string]string) string {
	if rule == "" || !strings.Contains(template, "{") {
		return renderTemplate(template, fallback)
	}
	if current := file.presentation.treeContext; current != nil && (current.node == rule || treeRuleDescendant(current.node, rule)) {
		return renderTemplate(template, treeFields(file, current.root, treeNodeValues(file, rule, current.root, current.values)))
	}
	// Exact node hits take precedence. A queryless container uses a descendant's
	// recorded context; namespaces and complete node segments prevent prefix aliases.
	var chosen *treeMatch
	for i := range file.treeMatches {
		match := &file.treeMatches[i]
		if match.Node == rule {
			chosen = match
			break
		}
		if chosen == nil && treeRuleDescendant(match.Node, rule) {
			chosen = match
		}
	}
	if chosen == nil {
		return renderTemplate(template, fallback)
	}
	fields := treeFields(file, chosen.Root, treeNodeValues(file, rule, chosen.Root, chosen.Values))
	return renderTemplate(template, fields)
}

func treeRuleDescendant(id, parent string) bool {
	childParts, parentParts := strings.SplitN(id, "@", 2), strings.SplitN(parent, "@", 2)
	if len(childParts) != len(parentParts) {
		return false
	}
	if len(childParts) == 2 && childParts[1] != parentParts[1] {
		return false
	}
	return strings.HasPrefix(childParts[0], parentParts[0]+".")
}
