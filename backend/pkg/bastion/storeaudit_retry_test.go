package bastion

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kubemg/kubemg/backend/pkg/db"
)

// flakySink answers each write with the next of its errors, then stores.
type flakySink struct {
	mu     sync.Mutex
	errs   []error
	calls  int
	stored []db.AuditEvent
}

func (s *flakySink) AppendAuditEvents(_ context.Context, events []db.AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if len(s.errs) > 0 {
		err := s.errs[0]
		s.errs = s.errs[1:]
		return err
	}
	s.stored = append(s.stored, events...)
	return nil
}

type sqlState string

func (s sqlState) Error() string    { return "SQLSTATE " + string(s) }
func (s sqlState) SQLState() string { return string(s) }

// One batch, and what became of it.
func TestABatchOutlivesAnUnreachableDatabase(t *testing.T) {
	restarting := fmt.Errorf("append audit events: %w", sqlState("57P03"))
	gone := fmt.Errorf("append audit events: %w", io.ErrUnexpectedEOF)
	for name, tc := range map[string]struct {
		errs          []error
		calls, stored int
	}{
		"a restart":                   {[]error{gone, restarting, restarting}, 4, 2},
		"a row the database refuses":  {[]error{sqlState("22001")}, 1, 0},
		"an error nobody knows":       {[]error{errors.New("odd")}, 1, 0},
		"an answer lost after commit": {[]error{gone, gorm.ErrDuplicatedKey}, 2, 0},
	} {
		sink := &flakySink{errs: tc.errs}
		auditor := NewStoreAuditor(sink, slog.New(slog.DiscardHandler), nil)
		auditor.retryDelay = time.Millisecond
		if left := auditor.flush(t.Context(), make([]db.AuditEvent, 2)); len(left) != 0 {
			t.Errorf("%s: %d records left in the batch", name, len(left))
		}
		if sink.calls != tc.calls || len(sink.stored) != tc.stored {
			t.Errorf("%s: %d writes stored %d records, want %d and %d",
				name, sink.calls, len(sink.stored), tc.calls, tc.stored)
		}
	}
}

// A server told to stop must not wait for a database that is not coming back.
func TestStoppingEndsTheWaitForTheDatabase(t *testing.T) {
	sink := &flakySink{errs: []error{io.EOF, io.EOF, io.EOF, io.EOF}}
	auditor := NewStoreAuditor(sink, slog.New(slog.DiscardHandler), nil)
	auditor.retryDelay = time.Hour
	auditor.Record(t.Context(), Event{Verb: "delete"})

	ctx, cancel := context.WithCancel(t.Context())
	go auditor.Run(ctx)
	cancel()
	select {
	case <-auditor.done:
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting for the database after being told to stop")
	}
}
