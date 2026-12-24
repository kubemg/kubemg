package api

import (
	"errors"
	"net/http"
	"testing"
)

/*
 * wasteReadErr.add carries the loop-continuation logic for each concurrent
 * resource reader. The property that matters: a 410 (truncated continue token)
 * must not stop the loop — the remaining namespaces are still readable.
 */

// TestWasteReadsTheNextNamespaceAfterAnExpiredToken covers the regression where
// a 410 on one namespace stopped reading subsequent ones. 410 means the
// continue token for a namespace expired; the next namespace's path is fresh
// and must still be attempted.
func TestWasteReadsTheNextNamespaceAfterAnExpiredToken(t *testing.T) {
	var re wasteReadErr

	// First namespace returns 410 (expired token → walk.truncated = true).
	truncatedWalk := pageWalk{truncated: true}
	if !re.add(truncatedWalk, nil) {
		t.Fatal("a truncated token must not stop the loop — want add() == true")
	}
	if !re.walk.truncated {
		t.Fatal("truncated must be carried forward after add()")
	}

	// Second namespace succeeds.
	if !re.add(pageWalk{}, nil) {
		t.Fatal("a clean read after truncation must continue the loop")
	}
	// Truncation from the first pass must survive into the final result.
	if !re.walk.truncated {
		t.Fatal("truncated flag must remain set after a subsequent clean read")
	}
}

// TestWasteStopsWhenOneKindIs403 covers the case where the cluster refuses a
// resource kind for the impersonated user. The loop must stop and the status
// is kept for renderWasteReadErr to report the cluster's own message.
func TestWasteStopsWhenOneKindIs403(t *testing.T) {
	var re wasteReadErr

	forbidden := pageWalk{status: http.StatusForbidden, body: []byte(`{"message":"pods is forbidden"}`)}
	if re.add(forbidden, nil) {
		t.Fatal("a non-zero status must stop the loop — want add() == false")
	}
	if re.walk.status != http.StatusForbidden {
		t.Fatalf("want status 403, got %d", re.walk.status)
	}
}

// TestWasteStopsOnNetError covers a proxy call that fails outright (tunnel
// down, timeout). The error is kept for renderWasteReadErr to report.
func TestWasteStopsOnNetError(t *testing.T) {
	var re wasteReadErr

	netErr := errors.New("tunnel closed")
	if re.add(pageWalk{}, netErr) {
		t.Fatal("a net error must stop the loop — want add() == false")
	}
	if re.net == nil || re.net.Error() != "tunnel closed" {
		t.Fatalf("want net error 'tunnel closed', got %v", re.net)
	}
}

// TestWasteCarriesTruncationAcrossNamespaces checks that truncation from an
// earlier namespace is not lost when a later one reads cleanly. The page-level
// truncation must surface in the final response so the console shows the
// "results may be incomplete" notice.
func TestWasteCarriesTruncationAcrossNamespaces(t *testing.T) {
	var re wasteReadErr

	namespaces := []struct {
		walk pageWalk
		want bool // expected return from add()
	}{
		{pageWalk{}, true},
		{pageWalk{truncated: true}, true},
		{pageWalk{}, true},
		{pageWalk{}, true},
	}

	for i, ns := range namespaces {
		if got := re.add(ns.walk, nil); got != ns.want {
			t.Errorf("namespace %d: add() = %v, want %v", i, got, ns.want)
		}
	}
	if !re.walk.truncated {
		t.Fatal("truncation from namespace 1 must be present in the final result")
	}
}
