package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/release"

	"github.com/kubemg/kubemg/backend/pkg/helm"
)

// subchartRelease is the Secret of a release with one subchart, installed from
// a chart that declares it under an alias. The helm CLI stores Helm's own type
// and KubeMG stores its own; only the second carries the subchart.
func subchartRelease(t *testing.T, byHelm bool) map[string]any {
	t.Helper()
	configMap := func(name string) []*chart.File {
		return []*chart.File{{Name: "templates/cm.yaml", Data: []byte(
			"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: " + name + "\ndata:\n  a: \"{{ .Values.a }}\"\n")}}
	}
	metadata := func(name string) *chart.Metadata {
		return &chart.Metadata{APIVersion: "v2", Name: name, Version: "1.0.0"}
	}
	build := func() *chart.Chart {
		loaded := &chart.Chart{Metadata: metadata("shop"), Templates: configMap("shop")}
		loaded.Metadata.Dependencies = []*chart.Dependency{{Name: "redis", Version: "1.0.0", Alias: "cache"}}
		loaded.SetDependencies(&chart.Chart{Metadata: metadata("redis"), Templates: configMap("cache")})
		return loaded
	}

	rendered, err := helm.Render(build(), nil, helm.ReleaseMeta{Name: "app", Namespace: "shop", Revision: 1, IsInstall: true}, nil)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	document, err := helm.NewRelease("app", "shop", 1, build(), nil, rendered, helm.StatusDeployed, "").Encode()
	if byHelm {
		document, err = json.Marshal(&release.Release{Name: "app", Namespace: "shop", Version: 1, Chart: build(),
			Config: map[string]any{}, Info: &release.Info{Status: release.StatusDeployed}, Manifest: rendered.Manifest})
	}
	if err != nil {
		t.Fatalf("encode release: %v", err)
	}
	payload, err := encodeHelmPayload(document)
	if err != nil {
		t.Fatalf("encode payload: %v", err)
	}
	return map[string]any{
		"metadata": map[string]any{"name": "sh.helm.release.v1.app.v1", "namespace": "shop",
			"labels": map[string]any{"owner": "helm", "name": "app", "version": "1"}},
		"type": "helm.sh/release.v1",
		"data": map[string]any{"release": payload},
	}
}

// Rendering a release without its subcharts gives a manifest without their
// objects, and an upgrade removes what the new manifest no longer has: the
// database and its claim, for a change of one value.
func TestAValuesEditNeverRemovesASubchartItCannotRender(t *testing.T) {
	for name, byHelm := range map[string]bool{"written by helm": true, "written by KubeMG": false} {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t)
			token := env.tokenFor(t, env.store.addUser("admin", "secret123", "admin"))
			cluster := env.store.addAgentCluster("edge", "dev", "agent-token")
			secret := subchartRelease(t, byHelm)
			agent := attachAgent(t, env, cluster, func(path string, _ url.Values) (int, any) {
				switch {
				case path == "/version":
					return http.StatusOK, map[string]any{"major": "1", "minor": "31", "gitVersion": "v1.31.4"}
				case path == "/apis":
					return http.StatusOK, map[string]any{"groups": []any{}}
				case path == "/api/v1":
					return http.StatusOK, map[string]any{"resources": []any{
						map[string]any{"name": "configmaps", "kind": "ConfigMap", "namespaced": true}}}
				case strings.HasSuffix(path, "/secrets"):
					return http.StatusOK, map[string]any{"items": []any{secret}}
				}
				return http.StatusOK, map[string]any{}
			})
			wrote := func(method, name string) bool {
				agent.mu.Lock()
				defer agent.mu.Unlock()
				for _, request := range agent.asked {
					path, _, _ := strings.Cut(request.Path, "?")
					if request.Method == method && strings.HasSuffix(path, "/"+name) {
						return true
					}
				}
				return false
			}
			base := "/api/v1/clusters/" + itoa(cluster.ID) + "/resources/helm/releases/app"

			// The editor says so before anything is typed, and only here.
			read := env.do(t, http.MethodGet, base+"/values?namespace=shop", token, nil)
			if warned := strings.Contains(read.Body.String(), "does not carry its whole chart"); read.Code != http.StatusOK || warned != byHelm {
				t.Errorf("reading the values: %d %s", read.Code, read.Body.String())
			}

			edit := env.do(t, http.MethodPut, base+"/values?namespace=shop", token, map[string]any{"yaml": "a: \"2\"\n"})
			if edit.Code != http.StatusOK {
				t.Fatalf("editing the values: %d %s", edit.Code, edit.Body.String())
			}
			if wrote(http.MethodDelete, "cache") {
				t.Error("the subchart's object was deleted")
			}
			if applied := wrote(http.MethodPut, "shop"); applied == byHelm {
				t.Errorf("applied to the cluster: %v", applied)
			}

			upgrade := env.do(t, http.MethodPost, base+"/upgrade?namespace=shop", token, map[string]any{"yaml": "a: \"3\"\n"})
			if refused := upgrade.Code == http.StatusConflict; refused != byHelm {
				t.Errorf("upgrading without a repository: %d %s", upgrade.Code, upgrade.Body.String())
			}
			if wrote(http.MethodDelete, "cache") {
				t.Error("the upgrade deleted the subchart's object")
			}
		})
	}
}
