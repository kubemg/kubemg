package api

import (
	"encoding/json"
	"testing"
)

// `kubectl get pods` names these, and the list showed them as a pod that is
// pending or running and well.
func TestAPodSaysWhatHoldsItBack(t *testing.T) {
	const app = `"containers":[{"name":"app"}]`
	for name, tc := range map[string]struct {
		pod      string
		reason   string
		restarts int32
	}{
		"a failing init container": {`{"spec":{` + app + `,"initContainers":[{"name":"migrate"}]},"status":{"phase":"Pending",
			"containerStatuses":[{"name":"app","state":{"waiting":{"reason":"PodInitializing"}}}],
			"initContainerStatuses":[{"name":"migrate","restartCount":7,"state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}}`,
			"Init:CrashLoopBackOff", 7},
		"an init container that just failed": {`{"spec":{` + app + `,"initContainers":[{"name":"migrate"}]},"status":{"phase":"Pending",
			"initContainerStatuses":[{"name":"migrate","restartCount":1,"state":{"terminated":{"exitCode":3}}}]}}`,
			"Init:ExitCode:3", 1},
		"a sidecar that fails beside a running app": {`{"spec":{` + app + `,"initContainers":[{"name":"proxy","restartPolicy":"Always"}]},"status":{"phase":"Running",
			"containerStatuses":[{"name":"app","ready":true,"restartCount":1,"state":{"running":{}}}],
			"initContainerStatuses":[{"name":"proxy","restartCount":9,"state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}}`,
			"Init:CrashLoopBackOff", 10},
		"an evicted pod": {`{"spec":{` + app + `},"status":{"phase":"Failed","reason":"Evicted"}}`, "Evicted", 0},
		"init containers that did their work": {`{"spec":{` + app + `,"initContainers":[{"name":"migrate"},{"name":"proxy","restartPolicy":"Always"}]},"status":{"phase":"Running",
			"containerStatuses":[{"name":"app","ready":true,"state":{"running":{}}}],
			"initContainerStatuses":[{"name":"migrate","restartCount":2,"state":{"terminated":{"exitCode":0,"reason":"Completed"}}},{"name":"proxy","state":{"running":{}}}]}}`,
			"", 0},
		"init containers waiting for their turn": {`{"spec":{` + app + `,"initContainers":[{"name":"a"},{"name":"b"}]},"status":{"phase":"Pending",
			"initContainerStatuses":[{"name":"a","state":{"running":{}}},{"name":"b","state":{"waiting":{"reason":"PodInitializing"}}}]}}`,
			"", 0},
	} {
		var pod podObject
		if err := json.Unmarshal([]byte(tc.pod), &pod); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if view := pod.view(); view.Reason != tc.reason || view.Restarts != tc.restarts {
			t.Errorf("%s: reason %q with %d restarts, want %q with %d", name, view.Reason, view.Restarts, tc.reason, tc.restarts)
		}
	}
}
