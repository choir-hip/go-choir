package coldpack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/s3cold"
)

const manifestLimit = 1 << 20

type Store interface {
	Prefix() string
	HeadObject(context.Context, string) (s3cold.ObjectMeta, error)
	PutFile(context.Context, string, string, string, int64) error
	GetToFile(context.Context, string, string, string) (int64, error)
}

type Report struct {
	DryRun          bool     `json:"dry_run"`
	Packs           int      `json:"packs"`
	PackIDs         []string `json:"pack_ids,omitempty"`
	Skipped         int      `json:"skipped"`
	Objects         int      `json:"objects"`
	LogicalBytes    int64    `json:"logical_bytes"`
	CompressedBytes int64    `json:"compressed_bytes"`
}

func (r *Report) Add(m Manifest) {
	r.Packs++
	if m.PackID != "" {
		r.PackIDs = append(r.PackIDs, m.PackID)
	}
	r.Objects += m.ObjectCount
	r.LogicalBytes += int64(m.LogicalBytes)
	r.CompressedBytes += int64(m.CompressedBytes)
}

func Prefix(s Store, computer, kind string) string {
	return s.Prefix() + "/guest-packs/" + computer + "/" + kind + "/"
}

// exchange never overwrites a mismatching key. Even a matching HEAD must
// pass a full GET and SHA check. A nil upload means read only.
func exchange(ctx context.Context, s Store, key string, limit int, upload []byte) ([]byte, bool, error) {
	meta, err := s.HeadObject(ctx, key)
	if err != nil {
		return nil, false, err
	}
	existed := meta.Exists
	dir, err := os.MkdirTemp("", "choir-guest-pack-*")
	if err != nil {
		return nil, false, err
	}
	defer os.RemoveAll(dir)
	if !existed && upload != nil {
		path := filepath.Join(dir, "upload")
		if len(upload) > limit {
			return nil, false, errors.New("upload too large")
		}
		if err := os.WriteFile(path, upload, 0600); err != nil {
			return nil, false, err
		}
		if err := s.PutFile(ctx, key, path, digest(upload), int64(len(upload))); err != nil {
			return nil, false, err
		}
		meta, err = s.HeadObject(ctx, key)
		if err != nil {
			return nil, false, err
		}
	}
	if !meta.Exists || meta.Size <= 0 || meta.Size > int64(limit) || !packRE.MatchString(meta.SHA256) ||
		(upload != nil && (meta.Size != int64(len(upload)) || digest(upload) != meta.SHA256)) {
		return nil, false, fmt.Errorf("missing or mismatched guest object HEAD for %s", key)
	}
	path := filepath.Join(dir, "download")
	n, err := s.GetToFile(ctx, key, path, meta.SHA256)
	if err != nil {
		return nil, false, err
	}
	if n != meta.Size {
		return nil, false, errors.New("guest object download size mismatch")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, meta.Size+1))
	if err != nil || int64(len(data)) != meta.Size || digest(data) != meta.SHA256 {
		return nil, false, errors.New("guest object download digest mismatch")
	}
	return data, existed, nil
}

func publish(ctx context.Context, s Store, p []byte, m Manifest) (bool, error) {
	key := Prefix(s, m.ComputerID, string(m.ObjectKind)) + m.PackID
	raw, exists, err := exchange(ctx, s, key+".pack.zst", maxCompressed, p)
	if err != nil {
		return false, err
	}
	if _, err := VerifyPack(bytes.NewReader(raw), m); err != nil {
		return false, err
	}
	// The manifest is the commit point. A retry can finish a pack-only upload.
	data, err := json.Marshal(m)
	if err != nil {
		return false, err
	}
	_, published, err := exchange(ctx, s, key+".manifest.json", manifestLimit, data)
	return exists && published, err
}

func fetch(ctx context.Context, s Store, computer, kind, id string) ([]og.Object, Manifest, error) {
	if err := ValidateScope(computer, kind); err != nil {
		return nil, Manifest{}, err
	}
	if !packRE.MatchString(id) {
		return nil, Manifest{}, errors.New("invalid pack ID")
	}
	key := Prefix(s, computer, kind) + id
	data, _, err := exchange(ctx, s, key+".manifest.json", manifestLimit, nil)
	if err != nil {
		return nil, Manifest{}, err
	}
	var m Manifest
	if json.Unmarshal(data, &m) != nil || m.PackID != id || m.ComputerID != computer || string(m.ObjectKind) != kind {
		return nil, Manifest{}, errors.New("invalid or misfiled guest pack manifest")
	}
	canonical, err := json.Marshal(m)
	if err != nil || !bytes.Equal(data, canonical) {
		return nil, Manifest{}, errors.New("noncanonical manifest")
	}
	p, _, err := exchange(ctx, s, key+".pack.zst", maxCompressed, nil)
	if err != nil {
		return nil, Manifest{}, err
	}
	objs, err := VerifyPack(bytes.NewReader(p), m)
	return objs, m, err
}
