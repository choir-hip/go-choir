//go:build linux

package capsule

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var controlSocketName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}\.sock$`)

// ListenAssignmentControlSocket creates a host-served Unix socket inside the
// active capsule's merged tree at /run/capsule/<name>, owned by the capsule's
// namespace identity. The capsule's processes can connect to it; the host
// listener closes when the capsule is destroyed.
func (e *Executor) ListenAssignmentControlSocket(capsuleID, name string) (net.Listener, error) {
	if !controlSocketName.MatchString(strings.TrimSpace(name)) {
		return nil, fmt.Errorf("invalid capsule control socket name %q", name)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	caps, ok := e.capsules[capsuleID]
	if !ok || caps.State != StateActive {
		return nil, fmt.Errorf("capsule %s is not active", capsuleID)
	}
	dir := filepath.Join(caps.MergedDir, "run", "capsule")
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("capsule %s has no /run/capsule directory", capsuleID)
	}
	path := filepath.Join(dir, name)
	_ = os.Remove(path)
	listener, err := listenUnixAt(path)
	if err != nil {
		return nil, fmt.Errorf("listen capsule control socket %s: %w", name, err)
	}
	if err := os.Chown(path, capsuleNamespaceHostID, capsuleNamespaceHostID); err != nil {
		_ = listener.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("chown capsule control socket %s: %w", name, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = listener.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("chmod capsule control socket %s: %w", name, err)
	}
	// Keep the socket from becoming reachable in the host mount namespace
	// beyond the capsule namespace identity.
	caps.listenerMu.Lock()
	caps.controlListeners = append(caps.controlListeners, listener)
	caps.listenerMu.Unlock()
	return listener, nil
}
