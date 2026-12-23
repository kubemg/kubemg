package db

import (
	"context"
	"database/sql/driver"
	"errors"
	"io"
	"net"
)

// IsUnavailable reports whether a statement failed because the database could
// not take it just now (it is restarting, failing over, out of connections or
// out of reach) rather than because of the statement. The same statement may
// succeed later. An error it does not recognise is not one of these.
func IsUnavailable(err error) bool {
	if err == nil {
		return false
	}
	var refused interface{ SQLState() string }
	if errors.As(err, &refused) && len(refused.SQLState()) == 5 {
		switch refused.SQLState()[:2] {
		case "08", // connection exception
			"53", // insufficient resources: connections, memory, disk
			"57": // operator intervention: shutdown, crash, starting up
			return true
		}
		// A standby that was the primary until a moment ago refuses writes.
		return refused.SQLState() == "25006"
	}
	var network net.Error
	return errors.As(err, &network) ||
		errors.Is(err, driver.ErrBadConn) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, context.DeadlineExceeded)
}
