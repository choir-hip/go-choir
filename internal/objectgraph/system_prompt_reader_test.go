package objectgraph

import (
	"context"
	"testing"
)

// The system prompt record holds an owner's role prompt: no desk reads it.
// Registered under the kernel (the writer), but the kernel's blanket read
// admission (reader.go readerAdmits) does not extend to this kind; only the
// owner, the kernel itself and the store read it.
func TestSystemPromptKindIsReadableByTheOwnerTheKernelAndTheStoreOnly(t *testing.T) {
	kind := ObjectKind("choir.system_prompt")
	for _, w := range []Writer{WriterOwner, WriterKernel, WriterStore} {
		if err := CheckReadAs(WithReader(context.Background(), w), kind); err != nil {
			t.Errorf("%s was refused: %v", w, err)
		}
	}
	// A desk's in-process call to an owner route keeps the desk as reader
	// (OwnerRouteReader declares the owner only if absent).
	desk := WithReaderIfAbsent(WithReader(context.Background(), WriterManagement), WriterOwner)
	if err := CheckReadAs(desk, kind); err == nil {
		t.Error("a desk's call through an owner route read a system prompt record")
	}
	for _, w := range []Writer{WriterTexture, WriterManagement, WriterEngineering, WriterResearch, WriterCorpusd, WriterDecisions, WriterShell, WriterOwnerFiles, WriterLease, "desk:somepackage"} {
		if err := CheckReadAs(WithReader(context.Background(), w), kind); err == nil {
			t.Errorf("%s may read a system prompt record", w)
		}
	}
}
