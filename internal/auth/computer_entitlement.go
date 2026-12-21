package auth

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
)

// Computer entitlement (docs/definitions/choir-free-tier-and-onboarding-2026-12-21.md,
// station O1). A cloud computer is a Firecracker VM on the host, so it is paid
// or invited; the free worldwide tier keeps its compute on the phone and costs
// the host a row in this table. users.computer_entitled says which an account
// is:
//
//   - A public sign-up (CreateAccountWithCredential) is written 0, source
//     "free". Signing up starts nothing and no longer waits on the host's room:
//     a free account holds no disk.
//   - Every row that existed when the column was added reads 1, source
//     "grandfathered" (the column default), whether or not it has a computer:
//     the owner, the paper, drill and reviewer accounts and every real user
//     keep their computers.
//   - An account the server makes itself (CreateUser: the operator's bootstrap
//     key, tests) takes the column default, so it is entitled.
//   - An operator entitles an account with `auth computer-entitlement grant`
//     (cmd/auth), which refuses unless the host's room can be read and has room
//     for one more computer.
//
// The decision is enforced where a computer is created, in the proxy
// (internal/proxy/computer_entitlement.go), by asking this store. Revoking
// entitlement never touches a computer that exists: it only stops a new one
// being created.
//
// Failure modes written before the code:
//
//	E1 a pre-existing account loses its computer (the default is 1, never 0)
//	E2 a free account is admitted a computer on an unreadable row (the reader
//	   returns an error and the proxy refuses on any error)
//	E3 an unknown source or a grant to a missing user writes something (both
//	   are refused before the UPDATE; a missing row changes nothing)
//	E4 a grant on a host with no room (the grant checks the room first and
//	   refuses when it cannot be read)

// Why an account is, or is not, entitled to a cloud computer.
const (
	EntitlementSourceGrandfathered = "grandfathered"
	EntitlementSourceFree          = "free"
	EntitlementSourceOperator      = "operator"
	EntitlementSourceInvited       = "invited"
)

// ErrBadEntitlementSource is a grant that names a source that is not one an
// operator may write.
var ErrBadEntitlementSource = errors.New("entitlement source must be operator or invited")

// userColumns is what scanUser reads.
const userColumns = "id, email, created_at, email_verified_at, computer_entitled, computer_entitlement_source"

// migrateComputerEntitlement adds the two columns. Rows that exist take the
// defaults, which are entitled and grandfathered; re-running is a no-op.
func (s *Store) migrateComputerEntitlement() error {
	for _, ddl := range []string{
		`ALTER TABLE users ADD COLUMN computer_entitled INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE users ADD COLUMN computer_entitlement_source TEXT NOT NULL DEFAULT 'grandfathered'`,
	} {
		if _, err := s.db.Exec(ddl); err != nil && !isDuplicateColumnErr(err) {
			return err
		}
	}
	return nil
}

// ComputerEntitled reports whether the account may have a cloud computer. Any
// error, including a missing row, is returned and the caller must treat it as
// not entitled (fail closed).
func (s *Store) ComputerEntitled(userID string) (bool, error) {
	var v int
	if err := s.db.QueryRow(`SELECT computer_entitled FROM users WHERE id = ?`, userID).Scan(&v); err != nil {
		return false, err
	}
	return v != 0, nil
}

// SetComputerEntitlement entitles an account (source operator or invited), or
// returns it to the free tier. It changes no computer. A missing user is
// sql.ErrNoRows and changes nothing.
func (s *Store) SetComputerEntitlement(userID string, entitled bool, source string) error {
	v := 0
	if entitled {
		if source != EntitlementSourceOperator && source != EntitlementSourceInvited {
			return ErrBadEntitlementSource
		}
		v = 1
	} else {
		source = EntitlementSourceFree
	}
	res, err := s.db.Exec(`UPDATE users SET computer_entitled = ?, computer_entitlement_source = ? WHERE id = ?`, v, source, userID)
	if err != nil {
		return fmt.Errorf("set computer entitlement: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	log.Printf("[auth] operation=computer_entitlement user_id=%s entitled=%t source=%s", userID, entitled, source)
	return nil
}

// RoomAdmitFromEnv is the host's room decision for one more computer, read
// from the same AUTH_ROOM_* settings the service runs with (host_room.go). An
// operator's grant asks it first: a computer is what takes disk, so the room
// that used to bound sign-up now bounds entitlement. Missing or unreadable
// settings refuse.
func RoomAdmitFromEnv(dbPath string) error {
	return newHostRoom(roomConfigFromEnv(), dbPath).admit()
}
