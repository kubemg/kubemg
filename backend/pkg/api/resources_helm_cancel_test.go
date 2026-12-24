package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart"

	"github.com/kubemg/kubemg/backend/pkg/helm"
)

// The browser closing part-way ends the run, but what was written by then is
// running, and has to be on record as a revision.
func TestAnUpgradeTheBrowserLeftIsStillRecorded(t *testing.T) {
	configMap := func(name string) *chart.File {
		return &chart.File{Name: "templates/" + name + ".yaml", Data: []byte(
			"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: " + name + "\ndata:\n  v: \"{{ .Values.v }}\"\n")}
	}
	loaded := &chart.Chart{
		Metadata:  &chart.Metadata{APIVersion: "v2", Name: "shop", Version: "1.0.0"},
		Values:    map[string]any{"v": "1"},
		Templates: []*chart.File{configMap("first"), configMap("second")},
	}
	rendered, err := helm.Render(loaded, nil, helm.ReleaseMeta{Name: "app", Namespace: "shop", Revision: 1, IsInstall: true}, nil)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	document, err := helm.NewRelease("app", "shop", 1, loaded, nil, rendered, helm.StatusDeployed, "").Encode()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	payload, err := encodeHelmPayload(document)
	if err != nil {
		t.Fatalf("encode payload: %v", err)
	}
	secret := map[string]any{
		"metadata": map[string]any{"name": "sh.helm.release.v1.app.v1", "namespace": "shop",
			"labels": map[string]any{"owner": "helm", "name": "app", "version": "1", "status": "deployed"}},
		"type": "helm.sh/release.v1", "data": map[string]any{"release": payload},
	}

	env := newTestEnv(t)
	token := env.tokenFor(t, env.store.addUser("admin", "secret123", "admin"))
	cluster := env.store.addAgentCluster("edge", "dev", "agent-token")
	ctx, leave := context.WithCancel(t.Context())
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
		case strings.HasSuffix(path, "/second"):
			leave() // "first" has been written by now
		}
		return http.StatusOK, map[string]any{}
	})

	req := httptest.NewRequest(http.MethodPut,
		"/api/v1/clusters/"+itoa(cluster.ID)+"/resources/helm/releases/app/values?namespace=shop",
		bytes.NewReader([]byte(`{"yaml":"v: \"2\"\n"}`))).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	env.router.ServeHTTP(httptest.NewRecorder(), req)

	agent.mu.Lock()
	defer agent.mu.Unlock()
	wrote, recorded := false, false
	for _, request := range agent.asked {
		path, _, _ := strings.Cut(request.Path, "?")
		wrote = wrote || request.Method == http.MethodPut && strings.HasSuffix(path, "/configmaps/first")
		recorded = recorded || request.Method == http.MethodPost && strings.HasSuffix(path, "/secrets")
	}
	if !wrote {
		t.Fatal("the run was meant to change the first object")
	}
	if !recorded {
		t.Error("an object was changed and no revision says so")
	}
}
