package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"helm.sh/helm/v3/pkg/chart"

	"github.com/kubemg/kubemg/backend/pkg/helm"
)

// helmCluster keeps the release's Secrets and object names it is sent, and
// refuses writes to one object while told to.
type helmCluster struct {
	mu      sync.Mutex
	agent   *scriptedAgent
	secrets map[string]map[string]any
	objects map[string]bool
	refuse  string
}

func (h *helmCluster) answer(path string, _ url.Values) (int, any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.agent.mu.Lock()
	request := h.agent.asked[len(h.agent.asked)-1]
	h.agent.mu.Unlock()
	name := path[strings.LastIndex(path, "/")+1:]

	switch {
	case path == "/version":
		return http.StatusOK, map[string]any{"major": "1", "minor": "31", "gitVersion": "v1.31.4"}
	case path == "/apis":
		return http.StatusOK, map[string]any{"groups": []any{}}
	case path == "/api/v1":
		return http.StatusOK, map[string]any{"resources": []any{
			map[string]any{"name": "configmaps", "kind": "ConfigMap", "namespaced": true}}}
	case strings.Contains(path, "/secrets"):
		if request.Method == http.MethodGet {
			items := []any{}
			for _, secret := range h.secrets {
				items = append(items, secret)
			}
			return http.StatusOK, map[string]any{"items": items}
		}
		if request.Method == http.MethodDelete {
			delete(h.secrets, name)
			return http.StatusOK, map[string]any{}
		}
		var secret map[string]any
		_ = json.Unmarshal(request.Body, &secret)
		h.secrets[helmSecretName(secret)] = secret
		return http.StatusOK, secret
	case request.Method == http.MethodDelete:
		delete(h.objects, name)
	case request.Method == http.MethodPut && name == h.refuse:
		return http.StatusUnprocessableEntity, map[string]any{"message": "refused"}
	case request.Method == http.MethodGet && !h.objects[name]:
		return http.StatusNotFound, map[string]any{}
	}
	return http.StatusOK, map[string]any{}
}

func (h *helmCluster) statuses() map[string]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]string{}
	for name, secret := range h.secrets {
		metadata, _ := secret["metadata"].(map[string]any)
		labels, _ := metadata["labels"].(map[string]any)
		out[name[strings.LastIndex(name, ".")+1:]], _ = labels["status"].(string)
	}
	return out
}

// An upgrade that switches an object off and fails before it gets to removing
// it must not leave that object without an owner.
func TestWhatAFailedUpgradeLeftBehindIsStillRemoved(t *testing.T) {
	configMap := func(name string) []byte {
		return []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: " + name + "\ndata:\n  v: \"{{ .Values.v }}\"\n")
	}
	loaded := &chart.Chart{
		Metadata: &chart.Metadata{APIVersion: "v2", Name: "shop", Version: "1.0.0"},
		Values:   map[string]any{"v": "1", "old": true},
		Templates: []*chart.File{
			{Name: "templates/app.yaml", Data: configMap("app")},
			{Name: "templates/old.yaml", Data: []byte("{{ if .Values.old }}\n" + string(configMap("old")) + "{{ end }}")},
		},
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

	for name, last := range map[string]struct {
		method, path string
		body         any
		statuses     map[string]string
	}{
		"the next upgrade": {http.MethodPut, "/values", map[string]any{"yaml": "old: false\nv: \"3\"\n"},
			map[string]string{"v1": "superseded", "v2": "failed", "v3": "deployed"}},
		"a rollback to where it was": {http.MethodPost, "/rollback", map[string]any{"revision": 1},
			map[string]string{"v1": "superseded", "v2": "failed", "v3": "deployed"}},
		"an uninstall": {http.MethodDelete, "", nil, map[string]string{}},
	} {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t)
			token := env.tokenFor(t, env.store.addUser("admin", "secret123", "admin"))
			cluster := env.store.addAgentCluster("edge", "dev", "agent-token")
			held := &helmCluster{
				agent:   &scriptedAgent{},
				objects: map[string]bool{"app": true, "old": true},
				refuse:  "app",
				secrets: map[string]map[string]any{"sh.helm.release.v1.app.v1": {
					"metadata": map[string]any{"name": "sh.helm.release.v1.app.v1", "namespace": "shop",
						"labels": map[string]any{"owner": "helm", "name": "app", "version": "1", "status": "deployed"}},
					"type": "helm.sh/release.v1", "data": map[string]any{"release": payload},
				}},
			}
			held.mu.Lock()
			held.agent = attachAgent(t, env, cluster, held.answer)
			held.mu.Unlock()
			base := "/api/v1/clusters/" + itoa(cluster.ID) + "/resources/helm/releases/app"

			failed := env.do(t, http.MethodPut, base+"/values?namespace=shop", token, map[string]any{"yaml": "old: false\nv: \"2\"\n"})
			if !strings.Contains(failed.Body.String(), "refused") {
				t.Fatalf("the upgrade was meant to fail: %d %s", failed.Code, failed.Body.String())
			}
			if got := held.statuses(); got["v1"] != "deployed" || got["v2"] != "failed" {
				t.Errorf("after the failure: %v, want v1 still deployed", got)
			}

			held.mu.Lock()
			held.refuse = ""
			held.mu.Unlock()
			rec := env.do(t, last.method, base+last.path+"?namespace=shop", token, last.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("%d %s", rec.Code, rec.Body.String())
			}
			held.mu.Lock()
			left := held.objects["old"]
			held.mu.Unlock()
			if want := last.path == "/rollback"; left != want {
				t.Errorf("the dropped object is there: %v, want %v", left, want)
			}
			got := held.statuses()
			if len(got) != len(last.statuses) {
				t.Errorf("revisions %v, want %v", got, last.statuses)
			}
			for revision, status := range last.statuses {
				if got[revision] != status {
					t.Errorf("%s is %q, want %q", revision, got[revision], status)
				}
			}
		})
	}
}
