package ui

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestConfirm(t *testing.T) {
	ok, err := confirm(context.Background(), strings.NewReader("Y\n"), io.Discard, "q?")
	if !ok || err != nil {
		t.Fatalf("y: %v %v", ok, err)
	}
	ok, err = confirm(context.Background(), strings.NewReader(""), io.Discard, "q?")
	if ok || err != nil {
		t.Fatalf("EOF: %v %v", ok, err)
	}

	// Ctrl-C while waiting for an answer aborts the prompt.
	r, w := io.Pipe()
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := confirm(ctx, r, io.Discard, "q?"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: err = %v", err)
	}
}
