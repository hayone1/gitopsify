package render

import (
	"bytes"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
)

// VersionChart makes Write change the version of the chart in dir whenever its
// files change. Flux only deploys a chart of a Git repository again when it has
// another version, and charts are often changed without one.
func (t *Tree) VersionChart(dir string) { t.charts = append(t.charts, path.Clean(dir)) }

var chartVersion = regexp.MustCompile(`(?m)^version:[ \t]*["']?([^"'\s]+)["']?[ \t]*$`)

const chartVersionMark = "gitopsify."

// chartVersions returns the Chart.yaml files to write instead of the tree's. A
// chart that is new or didn't change keeps its version, so that taking over a
// release doesn't restart its pods.
func (t *Tree) chartVersions(root *os.Root, earlier map[string]bool) map[string][]byte {
	out := map[string][]byte{}
	if root == nil {
		return out
	}
	for _, dir := range t.charts {
		meta := path.Join(dir, "Chart.yaml")
		want := t.files[meta]
		old, err := root.ReadFile(meta)
		m := chartVersion.FindSubmatch(want)
		had := chartVersion.FindSubmatch(old)
		if err != nil || m == nil || had == nil {
			continue
		}
		version := string(m[1])
		same := bytes.Equal(chartVersion.ReplaceAll(old, nil), chartVersion.ReplaceAll(want, nil))
		var content []byte
		inDir := func(p string) bool { return strings.HasPrefix(p, dir+"/") }
		for _, p := range t.Paths() {
			if !inDir(p) {
				continue
			}
			content = append(content, p+"\x00"+sum(t.files[p])+"\n"...)
			if p != meta {
				b, err := root.ReadFile(p)
				same = same && err == nil && bytes.Equal(b, t.files[p])
			}
		}
		for p := range earlier {
			if _, again := t.files[p]; inDir(p) && !again {
				same = false
			}
		}
		base, _, _ := strings.Cut(string(had[1]), chartVersionMark)
		sameVersion := strings.TrimRight(base, "+.") == version
		switch {
		case !sameVersion: // a new version of its own
			continue
		case same:
			out[meta] = old // with its quotes: 1.10 is a number without them
			continue
		case strings.Contains(version, "+"):
			version += "." + chartVersionMark + sum(content)[:8]
		default:
			version += "+" + chartVersionMark + sum(content)[:8]
		}
		loc := chartVersion.FindIndex(want)
		out[meta] = slices.Concat(want[:loc[0]], []byte("version: "+version), want[loc[1]:])
	}
	return out
}
