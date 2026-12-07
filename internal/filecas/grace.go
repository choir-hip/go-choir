package filecas

import "time"

const (
	// ChunkUploadGrace is how long the host keeps a chunk no root names from
	// its last write or claim before its sweep may collect it (the platform's
	// fileCASChunkUploadGrace is this value).
	ChunkUploadGrace = 24 * time.Hour
	// UnrootedTrust is how long a guest believes such a chunk is still held:
	// half of the grace, a margin for a slow or paused clock.
	UnrootedTrust = ChunkUploadGrace / 2
)
