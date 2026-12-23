// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/testkit"
)

// TestTranscripts replays every session transcript in testdata/sessions
// (internal/testkit's runner), each against a fresh server.
func TestTranscripts(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "sessions", "*.txt"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no transcripts found (%v)", err)
	}
	for _, f := range files {
		t.Run(strings.TrimSuffix(filepath.Base(f), ".txt"), func(t *testing.T) {
			t.Parallel()
			testkit.RunTranscript(t, f)
		})
	}
}
