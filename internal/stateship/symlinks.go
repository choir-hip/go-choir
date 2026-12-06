package stateship

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// escapingSymlinks lists the symlinks under root whose target (resolved one
// step, as the link says) is outside root. PostgreSQL reaches its WAL and its
// tablespaces through such links; a snapshot copies the link and not what it
// points at, so a snapshot of a data directory with one is not a consistent
// instant. root is canonicalised first. alias is another path of the same tree
// (the live state, when root is its snapshot): an absolute link into it is
// inside.
//
// allowStore lists, relative to root, the links that may point under
// /nix/store: NixOS's postgresql module links postgresql.conf in the data
// directory to a store path at every start; that is host configuration, not
// state, and the host that restores it writes its own link. Only those exact
// names, and only with a target under /nix/store/, are let through, and a
// link that resolves to or through one of them is refused (a chain into the
// store).
func escapingSymlinks(root, alias string, allowStore []string) ([]string, error) {
	allow := map[string]bool{}
	for _, a := range allowStore {
		allow[filepath.Clean(a)] = true
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	var aliasReal string
	if alias != "" {
		if a, aerr := filepath.EvalSymlinks(alias); aerr == nil {
			aliasReal = a
		} else {
			aliasReal = filepath.Clean(alias)
		}
	}
	inside := func(target string) bool {
		for _, base := range []string{real, aliasReal} {
			if base != "" && (target == base || strings.HasPrefix(target, base+string(filepath.Separator))) {
				return true
			}
		}
		return false
	}
	var allowedAbs []string
	for a := range allow {
		allowedAbs = append(allowedAbs, filepath.Join(real, a))
	}
	var out []string
	err = filepath.WalkDir(real, func(p string, de fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if de.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		link, err := os.Readlink(p)
		if err != nil {
			return err
		}
		target := link
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(p), target)
		}
		target = filepath.Clean(target)
		if rel, rerr := filepath.Rel(real, p); rerr == nil && allow[rel] && strings.HasPrefix(target, "/nix/store/") {
			return nil
		}
		if !inside(target) {
			out = append(out, p)
			return nil
		}
		for _, a := range allowedAbs { // a chain through an allowed store link
			if target == a || strings.HasPrefix(target, a+string(filepath.Separator)) {
				out = append(out, p)
				return nil
			}
		}
		return nil
	})
	return out, err
}
