package diagnostics

import (
	"strings"
	"testing"
)

func TestRingBufferSplitBoundarySecretRedaction(t *testing.T) {
	secret := "sk-proj-BOUNDARYSECRET1234567890ABCD"
	// Place secret so it straddles the exact 64 KB wrap-around boundary.
	rb := NewRingBuffer(MaxRingBufferBytes)
	pad := strings.Repeat("a", MaxRingBufferBytes-10) + "\n"
	_, _ = rb.Write([]byte(pad))
	_, _ = rb.Write([]byte(secret[:12]))
	_, _ = rb.Write([]byte(secret[12:24]))
	_, _ = rb.Write([]byte(secret[24:] + "\ndone\n"))

	tail := rb.Tail(MaxPersistedTailBytes)
	if strings.Contains(tail, "BOUNDARYSECRET") || strings.Contains(tail, "1234567890ABCD") {
		t.Fatalf("split secret leaked across 64 KB ring buffer boundary:\n%s", tail)
	}
	if !strings.Contains(tail, "done") {
		t.Fatalf("expected trailing non-secret output preserved, got:\n%s", tail)
	}

	// Also verify Tail() redacts secrets straddling the 16 KB Tail slice offset.
	rb2 := NewRingBuffer(MaxRingBufferBytes)
	_, _ = rb2.Write([]byte(strings.Repeat("b", MaxPersistedTailBytes) + secret + strings.Repeat("c", MaxPersistedTailBytes-10)))
	tail2 := rb2.Tail(MaxPersistedTailBytes)
	if strings.Contains(tail2, "BOUNDARYSECRET") || strings.Contains(tail2, "1234567890ABCD") {
		t.Fatalf("secret leaked across Tail slice boundary:\n%s", tail2)
	}
}

func FuzzRingBufferSplit(f *testing.F) {
	f.Add(10, 64, "sk-proj-FUZZSECRET1234567890ABCDEF")
	f.Add(0, 128, "github_pat_11FUZZ0123456789_abcdefghijklmnopqrst")
	f.Add(20, 96, "xai-FUZZSECRET1234567890ABCDEF")

	f.Fuzz(func(t *testing.T, splitIdx int, capSize int, payload string) {
		if capSize < 64 {
			capSize = 64
		}
		if capSize > 4096 {
			capSize = 4096
		}
		secret := "sk-proj-FUZZBOUNDARY9876543210ZYXW"
		if splitIdx < 0 {
			splitIdx = -splitIdx
		}
		splitIdx = splitIdx % len(secret)

		rb := NewRingBuffer(capSize)
		// Fill right up to wrap-around boundary.
		_, _ = rb.Write([]byte(strings.Repeat("x", capSize-splitIdx-1) + " "))
		_, _ = rb.Write([]byte(secret[:splitIdx]))
		_, _ = rb.Write([]byte(secret[splitIdx:] + " " + payload))

		tail := rb.Tail(capSize)
		if strings.Contains(tail, "FUZZBOUNDARY") || strings.Contains(tail, "9876543210ZYXW") {
			t.Fatalf("secret leaked in FuzzRingBufferSplit (cap=%d split=%d): %q", capSize, splitIdx, tail)
		}
	})
}
