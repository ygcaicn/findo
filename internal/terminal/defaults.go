// Package terminal configures styling before Bubble Tea's startup hook.
// Go initializes ready packages in import-path order, so findo/internal/terminal
// runs before github.com/charmbracelet/bubbletea. findo inherits terminal colors
// and uses reverse video; it does not need an OSC background-color probe, which
// otherwise waits up to five seconds in terminals that do not answer it.
package terminal

import "github.com/charmbracelet/lipgloss"

func init() { lipgloss.SetHasDarkBackground(false) }
