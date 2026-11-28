package app

import "encoding/json"

// Resolved once per aggregate and kept alongside its title. Rendering a group
// never scans members or runs a classifier/resolver to obtain its appearance.
type aggregateDisplay struct {
	Icon      string   `json:"icon"`
	Badges    []string `json:"badges"`
	Secondary string   `json:"secondary"`
	Tip       string   `json:"tip"`
}

func treeAggregateDisplay(node *ruleTreeNode, hit treeHit, title, location, preview string) ([]byte, error) {
	style := aggregateDisplay{Icon: "▸", Tip: location}
	file := fileEntry{name: title}
	file.presentation.metadata = hit.File.presentation.metadata
	if preview != "" {
		file = hit.File
	}
	for _, ancestor := range treeChain(node) {
		display := ancestor.Spec.Display.localized()
		if ancestor.Spec.Category != "" {
			file.presentation.category = ancestor.Spec.Category
		}
		fields := treeFields(file, hit.Match.Root, treeNodeValues(hit.File, ancestor.ID, hit.Match.Root, hit.Match.Values))
		if preview == "" {
			fields["entry.parent.name"], fields["entry.relative_path"] = "", ""
		}
		if display.Icon != nil {
			style.Icon = safeIcon(*display.Icon)
		}
		if display.Badges != nil {
			style.Badges = nil
			for _, badge := range *display.Badges {
				if !containsString(style.Badges, badge) {
					style.Badges = append(style.Badges, badge)
				}
			}
		}
		if display.Secondary != nil {
			style.Secondary = renderTemplate(*display.Secondary, fields)
		}
		if display.Tip != nil {
			style.Tip = renderTemplate(*display.Tip, fields)
		}
	}
	return json.Marshal(style)
}
