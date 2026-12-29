package storeoffline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
)

type syntheticReading struct {
	raw   []byte
	opens int
	read  int64
	io    SealedIOStats
}

// decodeChunkReport validates a sealed-chunk report against an independently
// supplied record pin, snapshot record geometry/identity and plaintext digest.
func decodeChunkReport(raw []byte, pin [32]byte, r snapshot.Record, contentSHA string) (*Report, error) {
	rep, err := DecodeAndValidateSealedChunkReport(raw)
	if err != nil {
		return nil, err
	}
	canonical, err := json.Marshal(rep)
	if err != nil || !bytes.Equal(canonical, raw) {
		return nil, errors.New("noncanonical chunk report")
	}
	h := rep.Snapshot
	if h.ID != fmt.Sprintf("%x", pin) || !validSHA256(contentSHA) ||
		rep.Physical.PageSize != int64(r.PageSize) || rep.Physical.PageCount != r.PageCount {
		return nil, errors.New("report does not match pinned source")
	}
	if err := checkExpected(h, Options{
		ExpectedComputerID:    r.ComputerID,
		ExpectedHead:          r.StoreHead,
		ExpectedHeadSequence:  r.StoreHeadSequence,
		ExpectedContentSHA256: contentSHA,
	}); err != nil {
		return nil, err
	}
	return rep, nil
}

// measureSynthetic exercises the production RunSealedChunks path on a pinned
// synthetic snapshot directory with a 1-chunk cache (matching the baseline
// test harness) or caller-configured cache via RunSealedChunks directly.
func measureSynthetic(ctx context.Context, cipher *computerevent.PrivateArtifactCipher, computer, dir string, pin [32]byte, now time.Time, afterScan func()) (*syntheticReading, error) {
	res, err := RunSealedChunks(ctx, SealedChunkOptions{
		SealedDir:            dir,
		ComputerID:           computer,
		RecordEventID:        "synthetic-event",
		ExpectedRecordSHA256: fmt.Sprintf("%x", pin),
		Cipher:               cipher,
		CacheChunks:          1,
		Now:                  func() time.Time { return now },
		afterScan:            afterScan,
	})
	if err != nil {
		return nil, err
	}
	return &syntheticReading{
		raw:   res.Raw,
		opens: res.IO.ChunkOpens,
		read:  res.IO.CiphertextReadBytes,
		io:    res.IO,
	}, nil
}
