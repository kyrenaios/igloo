// Package about says what this app is and what it's made from.
package about

import (
	_ "embed"
	"regexp"
	"strings"
)

// Version is the app's own version. Change it here for a release.
const Version = "0.1.2"

// Each line has a name, a version (empty if it isn't a Go module) and a license.
// TestComponentsMatchBuild says what to change after updating go.mod.
//
//go:embed components.tsv
var componentsTSV string

// Component is something by other people that's built into the app.
type Component struct{ Name, Version, License string }

// Components lists them by name.
func Components() []Component {
	var out []Component
	for line := range strings.Lines(componentsTSV) {
		if f := strings.Split(strings.TrimSpace(line), "\t"); len(f) == 3 {
			out = append(out, Component{f[0], f[1], f[2]})
		}
	}
	return out
}

var pseudo = regexp.MustCompile(`[-.]\d{14}-([0-9a-f]{12})$`)

// ShortVersion is the version, or just the commit if it has no release of its own.
func (c Component) ShortVersion() string {
	v := strings.TrimSuffix(c.Version, "+incompatible")
	if m := pseudo.FindStringSubmatch(v); m != nil {
		return m[1]
	}
	return v
}
