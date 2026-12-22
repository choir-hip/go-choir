package researchtools

import "context"

type captureMetadataKey struct{}

// WithCaptureMetadata attaches per-capture metadata (for example the Capture
// Router's search_lineage_id and search_discovered tags) to captures a Read
// writes through HostEgress. It never carries a page body.
func WithCaptureMetadata(ctx context.Context, meta map[string]string) context.Context {
	if len(meta) == 0 {
		return ctx
	}
	copied := make(map[string]string, len(meta))
	for k, v := range meta {
		copied[k] = v
	}
	return context.WithValue(ctx, captureMetadataKey{}, copied)
}

// CaptureMetadataFromContext returns a copy of the capture metadata attached
// to ctx, or nil.
func CaptureMetadataFromContext(ctx context.Context) map[string]string {
	if ctx == nil {
		return nil
	}
	meta, _ := ctx.Value(captureMetadataKey{}).(map[string]string)
	if len(meta) == 0 {
		return nil
	}
	out := make(map[string]string, len(meta))
	for k, v := range meta {
		out[k] = v
	}
	return out
}
