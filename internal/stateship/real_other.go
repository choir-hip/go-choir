//go:build !linux

package stateship

import "errors"

type realSys struct{}

func newRealSys(cfg *Config) System { return realSys{} }

var errNotLinux = errors.New("stateship runs on Linux with btrfs only")

func (realSys) FreeBytes(string) (uint64, error)      { return 0, errNotLinux }
func (realSys) MountOptions(string) ([]string, error) { return nil, errNotLinux }
func (realSys) MountsUnder(string) ([]string, error)  { return nil, errNotLinux }
func (realSys) NoCOW(string) ([]string, error)        { return nil, errNotLinux }
func (realSys) MaintenanceJobs() ([]string, error)    { return nil, errNotLinux }
func (realSys) EscapingSymlinks(root, alias string, allow []string) ([]string, error) {
	return escapingSymlinks(root, alias, allow)
}
