package auth

import (
	"errors"
	"time"
)

// Sign-up no longer closes when the host is full. A public sign-up is the free
// tier and holds no computer (computer_entitlement.go), so it takes no disk;
// the host's room (host_room.go) now bounds entitling an account to a cloud
// computer, which is what takes disk. An account that has a passkey is never
// closed out of signing in.
//
// The waitlist below is the owner's list of addresses the host once refused. Nothing
// adds to it now (K21 O1 retired the sign-up refusal that did); the table, its
// bounds and its sweep stay until the owner decides whether a cloud-computer
// waitlist replaces it. It keeps the normalised address, the first and last
// time seen, how many times, and a SHA-256 hash of the network source address
// that asked (unkeyed, so an IPv4 address could be recovered by guessing; kept
// only to bound what one source can add), and is deleted after waitlistTTL.

// ErrRegistrationClosed is the host having no room for another computer.
var ErrRegistrationClosed = errors.New("registration is closed")

const (
	// waitlistPerSourceMax is how many addresses one source may keep on the
	// list; waitlistTotalMax bounds the table; waitlistTTL is how long an
	// address stays. A stranger can add rows at the sign-up rate limit and
	// no faster than these allow.
	waitlistPerSourceMax = 5
	waitlistTotalMax     = 1000
	waitlistTTL          = 30 * 24 * time.Hour
)

// WaitlistEntry is one waitlisted address.
type WaitlistEntry struct {
	Email      string
	CreatedAt  time.Time
	LastSeenAt time.Time
	Attempts   int
}

// CountRegisteredUsers counts users holding at least one passkey.
func (s *Store) CountRegisteredUsers() (int, error) {
	var n int
	err := s.db.QueryRow("SELECT COUNT(DISTINCT user_id) FROM credentials").Scan(&n)
	return n, err
}

// AddRegistrationWaitlist records a refused sign-up; a repeat attempt of an
// address already listed bumps its count. A new address is stored only while
// its source and the table are under their bounds. Rows past waitlistTTL are
// deleted first. The key is the normalised address (normalizeEmailAddress,
// the one the address proof uses).
//
// It reports whether the address is on the list afterwards: false when the
// source or the table is at its bound and the address was not kept.
func (s *Store) AddRegistrationWaitlist(email, sourceHash string, now time.Time) (bool, error) {
	email = normalizeEmailAddress(email)
	now = now.UTC()
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM registration_waitlist WHERE last_seen_at < ?`, now.Add(-waitlistTTL)); err != nil {
		return false, err
	}
	res, err := tx.Exec(`UPDATE registration_waitlist SET last_seen_at = ?, attempts = attempts + 1 WHERE email = ?`, now, email)
	if err != nil {
		return false, err
	}
	recorded := true
	if n, _ := res.RowsAffected(); n == 0 {
		var fromSource, total int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM registration_waitlist WHERE source_hash = ?`, sourceHash).Scan(&fromSource); err != nil {
			return false, err
		}
		if err := tx.QueryRow(`SELECT COUNT(*) FROM registration_waitlist`).Scan(&total); err != nil {
			return false, err
		}
		if fromSource >= waitlistPerSourceMax || total >= waitlistTotalMax {
			recorded = false
		} else if _, err := tx.Exec(`INSERT INTO registration_waitlist (email, created_at, last_seen_at, attempts, source_hash) VALUES (?, ?, ?, 1, ?)`, email, now, now, sourceHash); err != nil {
			return false, err
		}
	}
	return recorded, tx.Commit()
}

// SweepRegistrationWaitlist deletes the addresses last seen more than
// waitlistTTL before now, whether or not anyone is being refused now.
func (s *Store) SweepRegistrationWaitlist(now time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM registration_waitlist WHERE last_seen_at < ?`, now.UTC().Add(-waitlistTTL))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// waitlistSource is the unit a stranger's waitlist allowance is counted in: a
// SHA-256 hash of an IPv4 address, or of the /64 of an IPv6 one (appSource's
// rule), so rotating the interface id inside one allocation is one source.
func waitlistSource(addr string) string {
	return hashIP(appSource(addr))
}

// ListRegistrationWaitlist returns the waitlist, oldest first.
func (s *Store) ListRegistrationWaitlist() ([]WaitlistEntry, error) {
	rows, err := s.db.Query("SELECT email, created_at, last_seen_at, attempts FROM registration_waitlist ORDER BY created_at, email")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WaitlistEntry
	for rows.Next() {
		var e WaitlistEntry
		if err := rows.Scan(&e.Email, &e.CreatedAt, &e.LastSeenAt, &e.Attempts); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
