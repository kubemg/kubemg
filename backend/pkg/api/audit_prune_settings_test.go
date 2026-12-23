package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kubemg/kubemg/backend/pkg/auditpolicy"
	"github.com/kubemg/kubemg/backend/pkg/db"
)

// unreadableSettings is a database that fails the one read and answers the rest.
type unreadableSettings struct{ *fakeStore }

func (unreadableSettings) Settings(context.Context) (map[string]string, error) {
	return nil, errors.New("connection reset by peer")
}

// A year of audit trail must not be cut to the default month because one read
// failed: what is deleted then does not come back when the database does.
func TestRetentionDeletesNothingWhileTheSettingsCannotBeRead(t *testing.T) {
	store := newFakeStore()
	store.settings[db.SettingAuditRetentionDays] = "365"
	now := time.Now().UTC()
	store.audit = []db.AuditEvent{
		{ID: 1, At: now.AddDate(0, 0, -400)},
		{ID: 2, At: now.AddDate(0, 0, -200)},
		{ID: 3, At: now},
	}

	(&server{store: unreadableSettings{store}, auditRetentionDays: 30}).pruneAudit(t.Context())
	if len(store.audit) != 3 {
		t.Fatalf("%d of 3 records left after a pass that could not read the settings", len(store.audit))
	}
	(&server{store: store, auditRetentionDays: 30}).pruneAudit(t.Context())
	if len(store.audit) != 2 {
		t.Fatalf("%d records left, want the 2 inside the chosen year", len(store.audit))
	}
}

func TestAFailedSettingsReadKeepsTheAuditPolicyInForce(t *testing.T) {
	store := newFakeStore()
	store.settings[db.SettingRecordExecSessions] = "false"
	policy := auditpolicy.New()

	(&server{store: store, recordings: "/recordings", auditPolicy: policy}).publishAuditPolicy(t.Context())
	if policy.RecordSessions() {
		t.Fatal("sessions are recorded although the setting is off")
	}
	(&server{store: unreadableSettings{store}, recordings: "/recordings", auditPolicy: policy}).publishAuditPolicy(t.Context())
	if policy.RecordSessions() {
		t.Error("a failed read turned session recording back on")
	}
}
