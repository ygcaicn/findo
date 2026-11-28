package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestAggregateDisplayInheritsAndOverridesThroughEveryLevel(t *testing.T) {
	for _, badges := range []string{"[]", "[shared]"} {
		t.Run(badges, func(t *testing.T) {
			_ = ruleStoreFixture(t)
			root := t.TempDir()
			data := filepath.Join(root, "Chrome1")
			writeFixture(t, data, "Default/a.tmp", "cache data")
			config := configFixture(t, root, "styles.yaml", fmt.Sprintf(`version: 1
namespace: styles
badges:
  rebuildable: {icon: "🧹", label: Rebuildable}
  shared: {icon: "👥", label: Shared}
rules:
  cache:
    roots: {paths: [%q]}
    priority: 200
    category: cache.browser
    labels: [cleanable]
    aggregate: {id: "{root.path}", name: "{root.name}"}
    display:
      icon: "🧭"
      badges: [rebuildable]
      name: "member:{entry.name}"
      secondary: Parent context
      tip: "{root.name} cache"
    rules:
      inherited:
        query: "type:f name:*.tmp"
        aggregate: {id: inherited, name: All temporary files}
        rules:
          override:
            query: "type:f name:*.tmp"
            labels: [child]
            aggregate: {id: override, name: Specific temporary files}
            display:
              icon: "📦"
              badges: %s
              name: "child:{entry.name}"
              tip: Child explanation
            rules:
              inherit-again:
                query: "type:f name:*.tmp"
                aggregate: {id: last, name: Last group}
`, data, badges))
			opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:cache@styles")
			if len(result.files) != 1 {
				t.Fatal(result)
			}
			store := indexedTreeFixture(t, opts, result)
			navigator := loadTreeNavigator(t, store.tree, "")
			m := newModel(opts)
			defer m.cancelScan()
			defer m.preview.Close()
			m.rows, m.scanning, m.height = store, false, 18
			checkNavigationMarker := func(navigator *treeNavigator, navigable bool) {
				t.Helper()
				m.tree = navigator
				for _, icons := range []string{"emoji", "text", "none"} {
					m.opts.icons = icons
					for _, width := range []int{48, 100} {
						m.width = width
						row := strings.Split(ansi.Strip(m.View()), "\n")[fileListTop]
						if strings.Contains(row, "▸ ") != navigable || ansi.StringWidth(row) > width {
							t.Fatalf("icons=%s width=%d navigable=%t: %q", icons, width, navigable, row)
						}
					}
				}
			}
			titles := []string{"Chrome1", "All temporary files", "Specific temporary files", "Last group"}
			childMarks := "📦"
			if badges != "[]" {
				childMarks += "👥"
			}
			for depth, title := range titles {
				if len(navigator.refs) != 1 {
					t.Fatal("unexpected group count", depth, navigator.refs)
				}
				file, ok := navigator.row(0)
				if !ok || file.groupKey == "" || file.presentation.name != title {
					t.Fatal("display.name replaced aggregate.name", depth, file)
				}
				checkNavigationMarker(navigator, true)
				wantMarks, wantTip := "🧭🧹", "Chrome1 cache"
				if depth >= 2 {
					wantMarks, wantTip = childMarks, "Child explanation"
				}
				if marks := opts.presentation.marks(file, "emoji"); marks != wantMarks {
					t.Fatal("wrong inherited aggregate marks", depth, marks, wantMarks)
				}
				if file.presentation.tip != wantTip || !strings.HasSuffix(file.presentation.secondary, " · Parent context") || file.covered != 1 {
					t.Fatal("group lost inherited context/member count", depth, file.presentation, file.covered)
				}
				if file.groupLocation != result.files[0].treeMatches[0].Root {
					t.Fatal("custom tip changed copy location", file.groupLocation)
				}
				if len(file.presentation.labels) != 0 || file.presentation.category != "aggregate" {
					t.Fatal("virtual group acquired file classification", file.presentation)
				}
				if marks := opts.presentation.marks(file, "none"); marks != "" {
					t.Fatal("none mode displayed aggregate icons", marks)
				}
				if depth == 0 && opts.presentation.marks(file, "text") != "G*" {
					t.Fatal("text aggregate fallback lost its badge")
				}
				// Exercise the DB fallback as well as the prefetched display row.
				clear(navigator.cache)
				cached, ok := navigator.row(0)
				if !ok || opts.presentation.marks(cached, "emoji") != wantMarks {
					t.Fatal("lazy aggregate read lost display settings")
				}
				navigator = loadTreeNavigator(t, store.tree, file.groupKey)
			}
			member, ok := navigator.row(0)
			if !ok || member.groupKey != "" || opts.presentation.marks(member, "emoji") != childMarks || member.presentation.name != "child:a.tmp" || member.presentation.tip != "Child explanation" {
				t.Fatal("member did not override inherited display", member)
			}
			checkNavigationMarker(navigator, false)
		})
	}
}
