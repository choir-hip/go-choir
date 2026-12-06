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
// instant. root is canonicalised first.
func escapingSymlinks(root string) ([]string, error) {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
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
		if target != real && !strings.HasPrefix(target, real+string(filepath.Separator)) {
			out = append(out, p)
		}
		return nil
	})
	return out, err
}
