package bastion

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/kubemg/kubemg/backend/pkg/auth"
	"github.com/kubemg/kubemg/backend/pkg/db"
)

// `kubectl logs -f job/x > file && next` relies on a log that stopped early
// looking different from one that finished.
func TestAFollowedLogCutShortIsNotACompleteResponse(t *testing.T) {
	const path = "/api/v1/clusters/1/proxy/api/v1/namespaces/team-a/pods/web-0/log?follow=true"

	for name, tc := range map[string]struct {
		end func(a *fakeAgent, id string)
		cut bool
	}{
		"the tunnel drops": {func(a *fakeAgent, _ string) { a.close() }, true},
		"the agent could not read on": {func(a *fakeAgent, id string) {
			_ = a.send(Message{Type: MessageStreamClose, ID: id, StreamClose: &StreamClose{Error: "unexpected EOF"}})
		}, true},
		"the container finished": {func(a *fakeAgent, id string) {
			_ = a.send(Message{Type: MessageStreamClose, ID: id, StreamClose: &StreamClose{}})
		}, false},
	} {
		h := newHarness(t)
		h.addCluster(1, "prod-eu", "kmg_valid")
		admin := h.addUser(10, "admin", db.SystemRoleAdmin)
		if _, err := h.dialStreamingAgent("kmg_valid", okResponse("{}"), func(a *fakeAgent, id string, _ StreamOpen) {
			_ = a.send(Message{Type: MessageStreamStart, ID: id, StreamStart: &StreamStart{Status: http.StatusOK}})
			_ = a.send(Message{Type: MessageStreamData, ID: id, StreamData: &StreamData{Data: []byte("line one\nline tw")}})
			tc.end(a, id)
		}); err != nil {
			t.Fatalf("dial agent: %v", err)
		}
		waitFor(t, func() bool { return h.gateway.Registry().Connected(1) })

		// The same two middlewares the server puts in front, in its order.
		router := gin.New()
		router.Use(BreakOffCutResponses(), gin.Recovery())
		router.Any("/api/v1/clusters/:id/proxy/*path", auth.RequireAuth(h.jwt), h.proxy.Handle)
		server := httptest.NewServer(router)
		t.Cleanup(server.Close)

		req, _ := http.NewRequest(http.MethodGet, server.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+h.token(admin))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if string(body) != "line one\nline tw" {
			t.Errorf("%s: the client read %q", name, body)
		}
		if cut := err != nil; cut != tc.cut {
			t.Errorf("%s: read error %v, want one: %v", name, err, tc.cut)
		}
	}
}
