package objectgraph

import (
	"context"
	"testing"
)

// The system prompt record holds an owner's role prompt: no desk reads it.
// Registered under the kernel (the writer), but the kernel's blanket read
// admission (reader.go readerAdmits) does not extend to this kind; only the
// owner, the kernel itself and the store read it.
func TestSystemPromptKindIsReadableByTheOwnerAndTheKernelOnly(t *testing.T) {
	kind := ObjectKind("choir.system_prompt")
	for _, w := range []Writer{WriterOwner, WriterKernel, WriterStore} {
		if err := CheckReadAs(WithReader(context.Background(), w), kind); err != nil {
			t.Errorf("%s was refused: %v", w, err)
		}
	}
	for _, w := range []Writer{WriterTexture, WriterManagement, WriterEngineering, WriterResearch, WriterCorpusd, WriterDecisions, WriterShell, WriterOwnerFiles, WriterLease, "desk:somepackage"} {
		if err := CheckReadAs(WithReader(context.Background(), w), kind); err == nil {
			t.Errorf("%s may read a system prompt record", w)
		}
	}
}
