package textureowner

import (
	"github.com/yusefmosiah/go-choir/internal/texturemedia"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
)

// textureMedia is the media a Write on this computer can place, or nil when
// no runtime is bound (a Write then accepts only image digests). The
// implementation is shared with the in-cell CheckWrite preview, which runs
// it read-only.
func (h *Handler) textureMedia() texturewrite.Media {
	if h == nil || h.Core == nil {
		return nil
	}
	return texturemedia.NativeFiles(h.Core.AssetStore(), false)
}
