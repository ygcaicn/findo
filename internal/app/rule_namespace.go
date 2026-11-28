package app

import "strings"

func validQualifiedRuleName(name string) bool {
	parts := strings.Split(name, "@")
	return len(parts) == 1 && validPresetName(parts[0]) || len(parts) == 2 && validPresetName(parts[0]) && validPresetName(parts[1])
}
func (catalog *ruleCatalog) inNamespace(namespace string) *ruleCatalog {
	if namespace == "" || catalog == nil {
		return catalog
	}
	copy := *catalog
	copy.namespace = namespace
	return &copy
}
func namespaceConfiguration(document configDocument, presets []appPreset, namespace string) (configDocument, []appPreset) {
	for i := range presets {
		presets[i].ID += "@" + namespace
		presets[i].Namespace = namespace
		for j := range presets[i].Aliases {
			presets[i].Aliases[j] += "@" + namespace
		}
	}
	classifiers := map[string]classifierSpec{}
	for id, spec := range document.Classifiers {
		spec.Namespace = namespace
		if spec.Display.Badges != nil {
			badges := append([]string(nil), (*spec.Display.Badges)...)
			for i, badge := range badges {
				if _, exists := document.Badges[badge]; exists {
					badges[i] = badge + "@" + namespace
				}
			}
			spec.Display.Badges = &badges
		}
		classifiers[id+"@"+namespace] = spec
	}
	badges := map[string]badgeSpec{}
	for id, spec := range document.Badges {
		badges[id+"@"+namespace] = spec
	}
	document.Classifiers, document.Badges = classifiers, badges
	return document, presets
}
