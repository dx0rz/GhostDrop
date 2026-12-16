package transfer

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type droppedReader struct{ sent bool }

func (r *droppedReader) Read(p []byte) (int, error) {
	if r.sent {
		return 0, io.ErrUnexpectedEOF
	}
	r.sent = true
	return copy(p, "partial"), nil
}

func TestInterruptedChunkLeavesEarlierBytesAndCanResume(t *testing.T) {
	partial := filepath.Join(t.TempDir(), "data.part")
	if err := os.WriteFile(partial, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := appendToChunk(partial, 5, &droppedReader{}, "", 0); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("interruption: %v", err)
	}
	old, err := os.ReadFile(partial)
	if err != nil || string(old) != "first" {
		t.Fatalf("previous chunk changed: %q, %v", old, err)
	}
	if written, err := appendToChunk(partial, 5, strings.NewReader("second"), "", 0); err != nil || written != 6 {
		t.Fatalf("resume: %d, %v", written, err)
	}
	newBytes, err := os.ReadFile(partial)
	if err != nil || string(newBytes) != "firstsecond" {
		t.Fatalf("resumed file: %q, %v", newBytes, err)
	}
}
