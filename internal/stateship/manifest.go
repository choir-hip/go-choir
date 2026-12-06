package stateship

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// WriteManifest prints one line per regular file in every configured key
// directory: label/relative-name, sha256, numeric owner, numeric group, mode
// (four octal digits), tab separated. Never content. A symlink, a socket, a
// device or a name with a control character refuses the whole listing, and
// nothing is printed.
func WriteManifest(cfg *Config, out io.Writer) error {
	text, err := BuildManifest(cfg.KeyDirs)
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, text)
	return err
}

// BuildManifest builds the listing for label -> directory.
func BuildManifest(dirs map[string]string) (string, error) {
	if len(dirs) == 0 {
		return "", errors.New("manifest: no key directory is configured")
	}
	labels := make([]string, 0, len(dirs))
	for l := range dirs {
		labels = append(labels, l)
	}
	sort.Strings(labels)
	var lines []string
	for _, label := range labels {
		root := dirs[label]
		if strings.ContainsAny(label, "\t\n/") || label == "" {
			return "", fmt.Errorf("manifest: bad label %q", label)
		}
		fi, err := os.Lstat(root)
		if err != nil {
			return "", fmt.Errorf("manifest: %s: %w", label, err)
		}
		if !fi.IsDir() {
			return "", fmt.Errorf("manifest: %s is not a directory (symlink or file)", label)
		}
		err = filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if p == root {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			for _, c := range rel {
				if c < 0x20 || c == 0x7f {
					return fmt.Errorf("manifest: refused: a name under %s has a control character", label)
				}
			}
			info, err := de.Info()
			if err != nil {
				return err
			}
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				return fmt.Errorf("manifest: refused: symlink at %s/%s", label, rel)
			case info.IsDir():
				return nil
			case !info.Mode().IsRegular():
				return fmt.Errorf("manifest: refused: %s/%s is not a regular file", label, rel)
			}
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				return errors.New("manifest: no numeric owner on this platform")
			}
			sum, err := hashFile(p)
			if err != nil {
				return err
			}
			lines = append(lines, fmt.Sprintf("%s/%s\t%s\t%d\t%d\t%04o\n", label, rel, sum, st.Uid, st.Gid, info.Mode().Perm()))
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, ""), nil
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// CompareManifests returns the differences between the source's listing and
// the replica's own, by name, checksum, numeric owner, group and mode. A
// difference names the file and the field, never a value of content.
func CompareManifests(source, replica string) []string {
	parse := func(s string) map[string][4]string {
		m := map[string][4]string{}
		for _, l := range strings.Split(s, "\n") {
			if l == "" {
				continue
			}
			f := strings.Split(l, "\t")
			if len(f) != 5 {
				m[l] = [4]string{"?", "?", "?", "?"}
				continue
			}
			m[f[0]] = [4]string{f[1], f[2], f[3], f[4]}
		}
		return m
	}
	a, b := parse(source), parse(replica)
	var diffs []string
	names := map[string]bool{}
	for n := range a {
		names[n] = true
	}
	for n := range b {
		names[n] = true
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, n := range sorted {
		x, inA := a[n]
		y, inB := b[n]
		switch {
		case inA && !inB:
			diffs = append(diffs, "missing on replica: "+n)
		case !inA && inB:
			diffs = append(diffs, "not on source: "+n)
		case x != y:
			var f []string
			for i, k := range []string{"checksum", "owner", "group", "mode"} {
				if x[i] != y[i] {
					f = append(f, k)
				}
			}
			diffs = append(diffs, fmt.Sprintf("differs (%s): %s", strings.Join(f, ","), n))
		}
	}
	return diffs
}
