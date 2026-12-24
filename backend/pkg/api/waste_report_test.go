package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kubemg/kubemg/backend/pkg/bastion"
	"github.com/kubemg/kubemg/backend/pkg/db"
)

/*
 * The waste report through its route and a real tunnel. waste_reads_test.go pins
 * wasteReadErr.add on its own; these pin what the four concurrent loops do with
 * it, which is where a namespace can go missing from the report.
 */

const wasteEmptyList = `{"metadata":{},"items":[]}`

// wasteCluster attaches a fake agent that answers each read by its path, and
// returns a function counting the reads whose path contains a string.
func wasteCluster(t *testing.T, env *testEnv, answer func(path string) (int, string)) (*db.Cluster, func(string) int) {
	t.Helper()
	cluster := env.store.addAgentCluster("edge", "dev", "kmg_agent-token")
	server := httptest.NewServer(env.router)
	t.Cleanup(server.Close)
	conn, err := dialAgent(t, server, cluster.AgentToken)
	if err != nil {
		t.Fatalf("dial agent: %v", err)
	}
	waitUntil(t, func() bool { return env.registry.Connected(cluster.ID) })

	var mu sync.Mutex
	var paths []string
	go func() {
		for {
			var msg bastion.Message
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if msg.Type != bastion.MessageRequest || msg.Request == nil {
				continue
			}
			mu.Lock()
			paths = append(paths, msg.Request.Path)
			mu.Unlock()
			status, body := answer(msg.Request.Path)
			if err := conn.WriteJSON(bastion.Message{
				Type: bastion.MessageResponse, ID: msg.ID,
				Response: &bastion.Response{
					Status: status,
					Header: map[string][]string{"Content-Type": {"application/json"}},
					Body:   []byte(body),
				},
			}); err != nil {
				return
			}
		}
	}()

	return cluster, func(part string) int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, path := range paths {
			if strings.Contains(path, part) {
				n++
			}
		}
		return n
	}
}

func readWaste(t *testing.T, env *testEnv, user *db.User, cluster *db.Cluster) *httptest.ResponseRecorder {
	t.Helper()
	return env.do(t, http.MethodGet, "/api/v1/clusters/"+itoa(cluster.ID)+"/metrics/waste",
		env.tokenFor(t, user), nil)
}

// A continue token that expires in one namespace cuts that namespace's list
// short. The namespace after it is still read, by every one of the four loops,
// and the report says it is partial.
func TestWasteReportReadsPastAnExpiredTokenForEveryKind(t *testing.T) {
	for _, kind := range []string{"pods", "statefulsets", "persistentvolumeclaims", "services"} {
		t.Run(kind, func(t *testing.T) {
			env, _ := newRefusalEnv(t)
			user := env.store.addUser("scoped", "secret123", db.RoleUser)
			cluster, reads := wasteCluster(t, env, func(path string) (int, string) {
				if !strings.Contains(path, "/a/"+kind) {
					return http.StatusOK, wasteEmptyList
				}
				if strings.Contains(path, "continue=") {
					return http.StatusGone, `{"kind":"Status","message":"expired","code":410}`
				}
				return http.StatusOK, `{"metadata":{"continue":"token"},"items":[{"metadata":{"name":"one","namespace":"a"}}]}`
			})
			env.store.grant(user.ID, cluster.ID, "view", []string{"a", "b"})

			rec := readWaste(t, env, user, cluster)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
			}
			if reads("/b/"+kind) == 0 {
				t.Error("namespace b was not read after the token expired in namespace a")
			}
			if !strings.Contains(rec.Body.String(), `"truncated":true`) {
				t.Error("the report does not say it is partial")
			}
		})
	}
}

// A kind the cluster refuses fails the report in the cluster's own words, rather
// than leaving a report that reads as "nothing to reclaim".
func TestWasteReportFailsWithTheClustersRefusal(t *testing.T) {
	for _, kind := range []string{"pods", "statefulsets", "persistentvolumeclaims", "services"} {
		t.Run(kind, func(t *testing.T) {
			env, _ := newRefusalEnv(t)
			admin := env.store.addUser("admin", "secret123", db.RoleAdmin)
			refusal := kind + " is forbidden by the cluster"
			cluster, _ := wasteCluster(t, env, func(path string) (int, string) {
				if strings.Contains(path, "/"+kind) {
					return http.StatusForbidden, `{"kind":"Status","message":"` + refusal + `","reason":"Forbidden","code":403}`
				}
				return http.StatusOK, wasteEmptyList
			})

			rec := readWaste(t, env, admin, cluster)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), refusal) {
				t.Fatalf("expected 403 with the cluster's message, got %d (%s)", rec.Code, rec.Body.String())
			}
		})
	}
}

// maxListItems bounds one kind across all its namespaces, not each of them.
func TestWasteReportSharesTheItemLimitAcrossNamespaces(t *testing.T) {
	env, _ := newRefusalEnv(t)
	user := env.store.addUser("scoped", "secret123", db.RoleUser)
	pod := `{"metadata":{"name":"p","namespace":"a"}}`
	page := `{"metadata":{"continue":"more"},"items":[` + strings.Repeat(pod+",", listPageSize-1) + pod + `]}`
	cluster, reads := wasteCluster(t, env, func(path string) (int, string) {
		if strings.Contains(path, "/pods") {
			return http.StatusOK, page
		}
		return http.StatusOK, wasteEmptyList
	})
	env.store.grant(user.ID, cluster.ID, "view", []string{"a", "b", "c"})

	rec := readWaste(t, env, user, cluster)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"truncated":true`) {
		t.Fatalf("expected a partial 200, got %d", rec.Code)
	}
	if got, want := reads("/pods"), maxListItems/listPageSize; got != want {
		t.Errorf("read %d pages of pods across three namespaces, want %d", got, want)
	}
}
