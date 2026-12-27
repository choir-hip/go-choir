package persistentdisk

import "testing"

// A large healthy disk must not permanently degrade Paper. Preserve the
// default and unknown-capacity behavior, and never relax critical checks.
func TestExpandedDiskWarning(t *testing.T) {
	for _, tc := range []struct {
		name              string
		used, total       uint64
		warning, critical bool
	}{
		{"paper", 105665146880, 134951424000, false, false},
		{"below", 85<<30 - 1, 100 << 30, false, false},
		{"warning", 85 << 30, 100 << 30, true, false},
		{"critical", 14 << 30, 16 << 30, true, true},
		{"default", 7 << 30, 8 << 30, true, true},
		{"defaultBelow", 7<<30 - 1, 8 << 30, false, false},
		{"unknown", 7 << 30, 0, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := Usage{TotalBytes: tc.total, UsedBytes: tc.used}
			if tc.total > tc.used {
				u.AvailBytes = tc.total - tc.used
			}
			guest := StatusFromGuestUsage(u)
			if guest.Warning != tc.warning || guest.Critical != tc.critical {
				t.Errorf("guest %+v", guest)
			}
			// With no measured total the host substitutes the default capacity.
			wantHostCritical := tc.critical
			if tc.total == 0 {
				wantHostCritical = true // 7 GiB of the default 8 GiB
			}
			if host := StatusFromHostImage(tc.used, tc.total); host.Warning != tc.warning || host.Critical != wantHostCritical {
				t.Errorf("host %+v", host)
			}
		})
	}
}
