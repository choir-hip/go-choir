package stateship

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Config is one host's settings. The file is written by the nix module into
// the store, and its path is baked into every unit and every authorized key,
// so no caller names it.
type Config struct {
	// source
	StatePath       string
	SnapshotsPath   string // outside StatePath, same filesystem
	FloorBytes      uint64 // free space floor (source: snapshots filesystem; replica: kept after a full send)
	ReapMarginBytes uint64 // the reaper acts below FloorBytes + this
	RateBytesPerSec int64  // 0: unlimited
	// ConfirmedAlertAfter: no confirmed pass for this long is reported.
	ConfirmedAlertAfter time.Duration
	LockWait            time.Duration

	// both: label -> directory of keys on this host
	KeyDirs map[string]string

	// replica
	ReplicaRoot     string // holds complete/ rehearsal/ and the status file
	Peer            string // the source's tunnel address
	SSHUser         string
	SendKey         string
	ConfirmKey      string
	ManifestKey     string
	KnownHosts      string
	FullSendBytes   uint64
	KeepFourHourly  int
	KeepDaily       int
	StallTimeout    time.Duration
	StatusEvery     time.Duration
	StaleAfter      time.Duration
	NoProgressAlert time.Duration // a send with no byte for this long is alerted (default 30m)

	// rehearsal (paths relative to the root of the snapshot)
	PGDataRel        string
	PGPort           int
	PGUID, PGGID     uint32
	PGBin            string // directory holding postgres
	ArtifactsRel     string
	SQLiteDirs       []string
	RecoveryTimeout  time.Duration
	StructureTimeout time.Duration
	TapeSample       int
	PGSuperuser      string
	// symlinks under StatePath, relative to it, that may point into /nix/store:
	// host configuration the host's own module rewrites, not state
	AllowStoreLinks []string
	// FreezeFile: while it exists every shipping command refuses (a planned
	// switch's freeze); the final pass names itself with -override-freeze
	FreezeFile string
	// The freeze binds the timers and every local command. Against the peer's
	// send, confirm and manifest keys it is advisory: `final` and `full` are part
	// of the source's grammar. While frozen the peer can make one in-flight send
	// at a time, confirm what it was sent (at most one pin exists, a new one
	// replaces the old) and start a full send where there is no history; it
	// cannot accumulate pins or snapshots, drop a newer or in-flight snapshot, or
	// run a local command.
	// MaintenanceTimers: exact names of the timers that defragment or balance
	// (default: the btrfsmaintenance names); one of them being enabled refuses a send
	MaintenanceTimers []string
	SSHPort           int           // the source's sshd port
	SendIdle          time.Duration // source: a send stream with no completed write for this long is killed (default 15m)
	RehearsalMaxAge   time.Duration // a rehearsal older than this, or none yet that long after the first pass, is alerted (default 36h)
	MaxSendDuration   time.Duration // a pass in progress longer than this, or no complete snapshot for this long, is alerted (default 24h)
	NetnsName         string        // the rehearsal's network namespace (default stateship-rehearse)
	// absolute paths of the programs this host runs (a unit's PATH is not trusted)
	BtrfsBin, SSHBin, IPBin, SetprivBin, SystemctlBin string
}

// fileConfig is the JSON form: seconds and whole GiB.
type fileConfig struct {
	StatePath           string            `json:"state_path"`
	SnapshotsPath       string            `json:"snapshots_path"`
	FloorGiB            uint64            `json:"floor_gib"`
	ReapMarginGiB       uint64            `json:"reap_margin_gib"`
	RateMiBPerSec       int64             `json:"rate_mib_per_sec"`
	ConfirmedAlertHours int               `json:"confirmed_alert_hours"`
	KeyDirs             map[string]string `json:"key_dirs"`
	ReplicaRoot         string            `json:"replica_root"`
	Peer                string            `json:"peer"`
	SSHUser             string            `json:"ssh_user"`
	SendKey             string            `json:"send_key"`
	ConfirmKey          string            `json:"confirm_key"`
	ManifestKey         string            `json:"manifest_key"`
	KnownHosts          string            `json:"known_hosts"`
	FullSendGiB         uint64            `json:"full_send_gib"`
	KeepFourHourly      int               `json:"keep_four_hourly"`
	KeepDaily           int               `json:"keep_daily"`
	StallMinutes        int               `json:"stall_minutes"`
	StaleMinutes        int               `json:"stale_minutes"`
	NoProgressMinutes   int               `json:"no_progress_minutes"`
	PGDataRel           string            `json:"pg_data_rel"`
	PGPort              int               `json:"pg_port"`
	PGUID               uint32            `json:"pg_uid"`
	PGGID               uint32            `json:"pg_gid"`
	PGBin               string            `json:"pg_bin"`
	ArtifactsRel        string            `json:"artifacts_rel"`
	SQLiteDirs          []string          `json:"sqlite_dirs"`
	RecoveryMinutes     int               `json:"recovery_minutes"`
	StructureMinutes    int               `json:"structure_minutes"`
	TapeSample          int               `json:"tape_sample"`
	PGSuperuser         string            `json:"pg_superuser"`
	AllowStoreLinks     []string          `json:"allowed_store_links"`
	FreezeFile          string            `json:"freeze_file"`
	MaintenanceTimers   []string          `json:"maintenance_timers"`
	SSHPort             int               `json:"ssh_port"`
	SendIdleMinutes     int               `json:"send_idle_minutes"`
	RehearsalMaxAgeHrs  int               `json:"rehearsal_max_age_hours"`
	MaxSendHours        int               `json:"max_send_hours"`
	NetnsName           string            `json:"netns_name"`
	BtrfsBin            string            `json:"btrfs_bin"`
	SSHBin              string            `json:"ssh_bin"`
	IPBin               string            `json:"ip_bin"`
	SetprivBin          string            `json:"setpriv_bin"`
	SystemctlBin        string            `json:"systemctl_bin"`
}

const gib = 1 << 30

func (f fileConfig) config() *Config {
	c := &Config{
		StatePath: f.StatePath, SnapshotsPath: f.SnapshotsPath,
		FloorBytes: f.FloorGiB * gib, ReapMarginBytes: f.ReapMarginGiB * gib,
		RateBytesPerSec:     f.RateMiBPerSec << 20,
		ConfirmedAlertAfter: time.Duration(f.ConfirmedAlertHours) * time.Hour,
		LockWait:            time.Minute,
		KeyDirs:             f.KeyDirs,
		ReplicaRoot:         f.ReplicaRoot, Peer: f.Peer, SSHUser: f.SSHUser,
		SendKey: f.SendKey, ConfirmKey: f.ConfirmKey, ManifestKey: f.ManifestKey, KnownHosts: f.KnownHosts,
		FullSendBytes: f.FullSendGiB * gib, KeepFourHourly: f.KeepFourHourly, KeepDaily: f.KeepDaily,
		StallTimeout: time.Duration(f.StallMinutes) * time.Minute, StatusEvery: 5 * time.Second,
		StaleAfter: time.Duration(f.StaleMinutes) * time.Minute, NoProgressAlert: time.Duration(f.NoProgressMinutes) * time.Minute,
		PGDataRel: f.PGDataRel, PGPort: f.PGPort, PGUID: f.PGUID, PGGID: f.PGGID, PGBin: f.PGBin,
		ArtifactsRel: f.ArtifactsRel, SQLiteDirs: f.SQLiteDirs,
		RecoveryTimeout:  time.Duration(f.RecoveryMinutes) * time.Minute,
		StructureTimeout: time.Duration(f.StructureMinutes) * time.Minute,
		TapeSample:       f.TapeSample, PGSuperuser: f.PGSuperuser,
		AllowStoreLinks: f.AllowStoreLinks, FreezeFile: f.FreezeFile, MaintenanceTimers: f.MaintenanceTimers, SSHPort: f.SSHPort, SendIdle: time.Duration(f.SendIdleMinutes) * time.Minute,
		RehearsalMaxAge: time.Duration(f.RehearsalMaxAgeHrs) * time.Hour, MaxSendDuration: time.Duration(f.MaxSendHours) * time.Hour, NetnsName: f.NetnsName,
		BtrfsBin: f.BtrfsBin, SSHBin: f.SSHBin, IPBin: f.IPBin, SetprivBin: f.SetprivBin, SystemctlBin: f.SystemctlBin,
	}
	return c
}

func (c *Config) file() fileConfig {
	return fileConfig{
		StatePath: c.StatePath, SnapshotsPath: c.SnapshotsPath,
		FloorGiB: c.FloorBytes / gib, ReapMarginGiB: c.ReapMarginBytes / gib,
		RateMiBPerSec: c.RateBytesPerSec >> 20, ConfirmedAlertHours: int(c.ConfirmedAlertAfter / time.Hour),
		KeyDirs: c.KeyDirs, ReplicaRoot: c.ReplicaRoot, Peer: c.Peer, SSHUser: c.SSHUser,
		SendKey: c.SendKey, ConfirmKey: c.ConfirmKey, ManifestKey: c.ManifestKey, KnownHosts: c.KnownHosts,
		FullSendGiB: c.FullSendBytes / gib, KeepFourHourly: c.KeepFourHourly, KeepDaily: c.KeepDaily,
		StallMinutes: int(c.StallTimeout / time.Minute), StaleMinutes: int(c.StaleAfter / time.Minute), NoProgressMinutes: int(c.NoProgressAlert / time.Minute),
		PGDataRel: c.PGDataRel, PGPort: c.PGPort, PGUID: c.PGUID, PGGID: c.PGGID, PGBin: c.PGBin,
		ArtifactsRel: c.ArtifactsRel, SQLiteDirs: c.SQLiteDirs,
		RecoveryMinutes: int(c.RecoveryTimeout / time.Minute), StructureMinutes: int(c.StructureTimeout / time.Minute),
		TapeSample: c.TapeSample, PGSuperuser: c.PGSuperuser,
		AllowStoreLinks: c.AllowStoreLinks, FreezeFile: c.FreezeFile, MaintenanceTimers: c.MaintenanceTimers, SSHPort: c.SSHPort, SendIdleMinutes: int(c.SendIdle / time.Minute),
		RehearsalMaxAgeHrs: int(c.RehearsalMaxAge / time.Hour), MaxSendHours: int(c.MaxSendDuration / time.Hour), NetnsName: c.NetnsName,
		BtrfsBin: c.BtrfsBin, SSHBin: c.SSHBin, IPBin: c.IPBin, SetprivBin: c.SetprivBin, SystemctlBin: c.SystemctlBin,
	}
}

// LoadConfig reads and validates the config file.
func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f fileConfig
	dec := json.NewDecoder(bytesReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return f.config(), nil
}

// SaveConfigForTest writes c in the file form (used by tests).
func SaveConfigForTest(path string, c *Config) error {
	b, err := json.MarshalIndent(c.file(), "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func (c *Config) needSource() error {
	if c.StatePath == "" || c.SnapshotsPath == "" {
		return errors.New("config: state_path and snapshots_path are required on a source")
	}
	if !filepath.IsAbs(c.StatePath) || !filepath.IsAbs(c.SnapshotsPath) {
		return errors.New("config: paths must be absolute")
	}
	return nil
}

func (c *Config) needReplica() error {
	if c.ReplicaRoot == "" || !filepath.IsAbs(c.ReplicaRoot) {
		return errors.New("config: replica_root must be an absolute path")
	}
	return nil
}

func (c *Config) sendIdle() time.Duration { return orDur(c.SendIdle, 15*time.Minute) }
func (c *Config) rehearsalMaxAge() time.Duration {
	return orDur(c.RehearsalMaxAge, 36*time.Hour)
}
func (c *Config) maxSend() time.Duration { return orDur(c.MaxSendDuration, 24*time.Hour) }
func (c *Config) netns() string {
	if c.NetnsName != "" {
		return c.NetnsName
	}
	return "stateship-rehearse"
}

// maintenanceTimers: the names a send refuses on; exact, so an unrelated timer
// that happens to contain "balance" does not block shipping.
func (c *Config) maintenanceTimers() []string {
	if len(c.MaintenanceTimers) > 0 {
		return c.MaintenanceTimers
	}
	return []string{"btrfs-balance.timer", "btrfs-defrag.timer", "btrfs-defragment.timer"}
}

func matchesMaintenance(unit string, names []string) bool {
	for _, n := range names {
		if unit == n {
			return true
		}
	}
	return false
}
