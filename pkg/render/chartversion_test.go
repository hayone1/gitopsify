package render

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChartVersionFollowsItsFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(version string, files map[string]string) (string, int) {
		t.Helper()
		tree := NewTree()
		if err := tree.AddYAML("chart/Chart.yaml", map[string]any{"name": "a", "version": version}); err != nil {
			t.Fatal(err)
		}
		for p, data := range files {
			tree.Add("chart/"+p, []byte(data))
		}
		tree.VersionChart("chart")
		res, err := tree.Write(dir, WriteOptions{})
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "chart", "Chart.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		_, v, _ := strings.Cut(strings.TrimSpace(string(b)), "version: ")
		return v, len(res.Changed)
	}
	one := map[string]string{"templates/a.yaml": "1", "templates/b.yaml": "1"}
	if v, _ := write("0.1.0", one); v != "0.1.0" {
		t.Errorf("new chart: %s", v)
	}
	if v, n := write("0.1.0", one); v != "0.1.0" || n != 0 {
		t.Errorf("unchanged: %s, %d files changed", v, n)
	}
	two := map[string]string{"templates/a.yaml": "2", "templates/b.yaml": "1"}
	changed, _ := write("0.1.0", two)
	if !strings.HasPrefix(changed, "0.1.0+gitopsify.") {
		t.Errorf("changed template: %s", changed)
	}
	if v, n := write("0.1.0", two); v != changed || n != 0 {
		t.Errorf("unchanged after a change: %s, %d files changed", v, n)
	}
	if v, _ := write("0.1.0", map[string]string{"templates/a.yaml": "2"}); v == changed || v == "0.1.0" {
		t.Errorf("removed template: %s", v)
	}
	if v, _ := write("0.2.0", one); v != "0.2.0" {
		t.Errorf("new version: %s", v)
	}
	if v, _ := write("0.2.0+build.1", one); v != "0.2.0+build.1" {
		t.Errorf("new version with metadata: %s", v)
	}
	for range 2 { // YAML would read 1.10 as 1.1
		if v, _ := write("1.10", one); v != `"1.10"` {
			t.Errorf("two-part version: %s", v)
		}
	}
	if v, _ := write("0.2.0+build.1", one); v != "0.2.0+build.1" {
		t.Errorf("back to the version with metadata: %s", v)
	}
	if v, _ := write("0.2.0+build.1", two); !strings.HasPrefix(v, "0.2.0+build.1.gitopsify.") {
		t.Errorf("changed with metadata: %s", v)
	}
}
