package about

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// The list must name exactly the modules that are built into the app.
func TestComponentsMatchBuild(t *testing.T) {
	cmd := exec.Command("go", "list", "-deps", "-f",
		"{{with .Module}}{{if not .Main}}{{with .Replace}}{{.Path}}\t{{.Version}}{{else}}{{.Path}}\t{{.Version}}{{end}}{{end}}{{end}}", "igloo")
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	built := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		if line != "" {
			built[line] = true
		}
	}
	for _, c := range Components() {
		if c.License == "" {
			t.Errorf("%s has no license text", c.Name)
		}
		if c.Version == "" { // not a module
			continue
		}
		line := c.Name + "\t" + c.Version
		if !built[line] {
			t.Errorf("components.tsv lists %q, which isn't built in", line)
		}
		delete(built, line)
	}
	for line := range built {
		t.Errorf("components.tsv lacks %q; check its license and add it", line)
	}
}

func TestComponentsAreSorted(t *testing.T) {
	if !slices.IsSortedFunc(Components(), func(a, b Component) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	}) {
		t.Error("components.tsv isn't sorted by name")
	}
}

func TestShortVersion(t *testing.T) {
	for in, want := range map[string]string{
		"v1.2.3":                                  "v1.2.3",
		"v25.12.19+incompatible":                  "v25.12.19",
		"v0.0.0-20261204153200-39a299002c94":      "39a299002c94",
		"v0.2612.1-0.20261223023547-fcd011b4fe66": "fcd011b4fe66",
		"": "",
	} {
		if got := (Component{Version: in}).ShortVersion(); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
