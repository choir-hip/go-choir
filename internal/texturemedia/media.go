package texturemedia

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/imageblob"
	"github.com/yusefmosiah/go-choir/internal/ownerfiles"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
)

// Files is the desk's reach to the computer's asset store and the owner's
// Files at Write time (station L8): {{image}} reads a picture the engineer
// saved in Files and stores it; {{file}} checks the file is there. Files are
// read beneath the Files root only: the path is validated, then resolved
// through symlinks and held under the root.
//
// ReadOnly is the in-cell CheckWrite preview (K19 T2): it performs the same
// path, size, type and digest checks with no asset-store write, so Check is
// read-only while its preview equals the commit's.
type Files struct {
	Images    *imageblob.Store
	FilesRoot string
	ReadOnly  bool
}

var _ texturewrite.Media = (*Files)(nil)

// New returns the media a Write on this computer can place, or nil when no
// runtime is bound (a Write then accepts only image digests).
func New(images *imageblob.Store, filesRoot string, readOnly bool) *Files {
	return &Files{Images: images, FilesRoot: filesRoot, ReadOnly: readOnly}
}

// NativeFiles returns the media rooted at the configured Files root.
func NativeFiles(images *imageblob.Store, readOnly bool) *Files {
	return &Files{Images: images, FilesRoot: provideriface.ResolveFilesRoot(""), ReadOnly: readOnly}
}

func (m *Files) HasImage(digest string) bool { return m != nil && m.Images.Has(digest) }

// resolve returns the regular file a Files path names, held under the root.
func (m *Files) resolve(filesPath string) (string, os.FileInfo, error) {
	if err := texturedoc.ValidFilesPath(filesPath); err != nil {
		return "", nil, fmt.Errorf("the Files path %v", err)
	}
	root, err := filepath.EvalSymlinks(m.FilesRoot)
	if err != nil {
		return "", nil, fmt.Errorf("Files are not reachable")
	}
	abs, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(filesPath)))
	if err != nil {
		return "", nil, fmt.Errorf("%s is not in Files; the engineer saves the file there first and reports its path", filesPath)
	}
	if abs != root && !strings.HasPrefix(abs, root+string(filepath.Separator)) {
		return "", nil, fmt.Errorf("%s resolves outside Files", filesPath)
	}
	if rel, err := filepath.Rel(root, abs); err != nil || rel == ownerfiles.MailDir || strings.HasPrefix(rel, ownerfiles.MailDir+string(filepath.Separator)) {
		// A link elsewhere in Files must not reach the mailbox either.
		return "", nil, fmt.Errorf("%s resolves into the mailbox, which is not a file of the Files app", filesPath)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s is not a file in Files", filesPath)
	}
	return abs, info, nil
}

func (m *Files) ImportImage(_ context.Context, filesPath string) (string, int, int, error) {
	abs, info, err := m.resolve(filesPath)
	if err != nil {
		return "", 0, 0, err
	}
	if info.Size() > provider.MaxImageInputBytes {
		return "", 0, 0, fmt.Errorf("%s is %d bytes; an image may be at most %d", filesPath, info.Size(), provider.MaxImageInputBytes)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", 0, 0, fmt.Errorf("read %s: %v", filesPath, err)
	}
	var digest string
	if m.ReadOnly {
		digest, _, err = m.Images.Probe(data)
	} else {
		var ref string
		ref, _, err = m.Images.Put(data)
		digest = strings.TrimPrefix(ref, "artifact:sha256:")
	}
	if err != nil {
		return "", 0, 0, fmt.Errorf("%s is not usable as an image (save a PNG, JPEG or GIF; SVG is not stored): %v", filesPath, err)
	}
	var width, height int
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		width, height = cfg.Width, cfg.Height
	}
	return digest, width, height, nil
}

func (m *Files) FileInfo(_ context.Context, filesPath string) (string, error) {
	if _, _, err := m.resolve(filesPath); err != nil {
		return "", err
	}
	if mt, _, err := mime.ParseMediaType(mime.TypeByExtension(strings.ToLower(filepath.Ext(filesPath)))); err == nil && mt != "" {
		return mt, nil
	}
	return "application/octet-stream", nil
}
