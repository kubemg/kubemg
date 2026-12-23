package helm

import (
	"slices"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
)

// A subchart that is switched off, or installed under another name, has to stay
// so when the release is rendered again from the chart stored on it. Helm works
// that out by rewriting the chart's list of dependencies as it renders.
func TestARenderLeavesTheListOfSubchartsAsItWas(t *testing.T) {
	configMap := func(chartName string) []*chart.File {
		return []*chart.File{{Name: "templates/cm.yaml", Data: []byte(
			"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Chart.Name }}\ndata:\n  from: " + chartName + "\n")}}
	}
	subchart := func(name string) *chart.Chart {
		return &chart.Chart{
			Metadata:  &chart.Metadata{APIVersion: "v2", Name: name, Version: "1.0.0"},
			Templates: configMap(name),
		}
	}
	loaded := &chart.Chart{
		Metadata: &chart.Metadata{APIVersion: "v2", Name: "shop", Version: "1.0.0", Dependencies: []*chart.Dependency{
			{Name: "postgresql", Version: "1.0.0", Condition: "postgresql.enabled"},
			{Name: "redis", Version: "1.0.0", Alias: "cache"},
		}},
		Values:    map[string]any{"postgresql": map[string]any{"enabled": true}},
		Templates: configMap("shop"),
	}
	loaded.SetDependencies(subchart("postgresql"), subchart("redis"))

	values := map[string]any{"postgresql": map[string]any{"enabled": false}}
	render := func(from *chart.Chart, revision int) (*Rendered, []string) {
		t.Helper()
		rendered, err := Render(from, values, ReleaseMeta{Name: "shop", Namespace: "shop", Revision: revision}, nil)
		if err != nil {
			t.Fatalf("render: %v", err)
		}
		names := make([]string, 0, len(rendered.Objects))
		for _, object := range rendered.Objects {
			names = append(names, object.Name)
		}
		slices.Sort(names)
		return rendered, names
	}

	want := []string{"cache", "shop"}
	rendered, installed := render(loaded, 1)
	if !slices.Equal(installed, want) {
		t.Fatalf("installed %v, want %v", installed, want)
	}

	document, err := NewRelease("shop", "shop", 1, loaded, values, rendered, StatusDeployed, "").Encode()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	stored, err := ParseRelease(document)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	again, err := stored.LoadedChart()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, upgraded := render(again, 2); !slices.Equal(upgraded, want) {
		t.Errorf("rendered again from the release: %v, want %v", upgraded, want)
	}
}
