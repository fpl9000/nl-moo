// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package password

import (
	"errors"
	"strings"
	"testing"
)

// cheap are parameters that make tests fast. They are far too weak for real
// passwords, which always use DefaultParams.
var cheap = Params{Memory: 64, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32}

// TestHashAndVerify: a hash verifies its own password and no other, two
// hashes of one password differ (their salts do), and the encoding names the
// algorithm and parameters.
func TestHashAndVerify(t *testing.T) {
	h1, err := HashWith("hunter2", cheap)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := HashWith("hunter2", cheap)
	if err != nil {
		t.Fatal(err)
	}
	if h1 == h2 {
		t.Error("two hashes of one password are equal; the salt is not random")
	}
	if !strings.HasPrefix(h1, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Errorf("encoding = %q", h1)
	}
	for _, c := range []struct {
		pw   string
		want bool
	}{{"hunter2", true}, {"hunter3", false}, {"", false}, {"Hunter2", false}} {
		ok, err := Verify(c.pw, h1)
		if err != nil || ok != c.want {
			t.Errorf("Verify(%q) = %v, %v; want %v", c.pw, ok, err, c.want)
		}
	}
}

// TestDefaultParams: the server's own parameters work end to end.
func TestDefaultParams(t *testing.T) {
	if testing.Short() {
		t.Skip("argon2id with 64 MiB is slow under -short")
	}
	h, err := Hash("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Errorf("encoding = %q", h)
	}
	if ok, err := Verify("correct horse", h); !ok || err != nil {
		t.Errorf("Verify = %v, %v", ok, err)
	}
}

// TestMalformed: Verify refuses anything that is not a well-formed argon2id
// hash rather than treating it as a wrong password.
func TestMalformed(t *testing.T) {
	good, _ := HashWith("x", cheap)
	parts := strings.Split(good, "$")
	cases := []string{
		"",
		"hunter2",
		"$argon2i$v=19$m=64,t=1,p=1$" + parts[4] + "$" + parts[5],
		"$argon2id$v=16$m=64,t=1,p=1$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=64,t=1$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=0,t=1,p=1$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=99999999999,t=1,p=1$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=64,t=1,p=1x$" + parts[4] + "$" + parts[5],
		"$argon2id$v=19$m=64,t=1,p=1$!!$" + parts[5],
		"$argon2id$v=19$m=64,t=1,p=1$" + parts[4] + "$",
		good + "$extra",
	}
	for _, c := range cases {
		if _, err := Verify("x", c); !errors.Is(err, ErrMalformed) {
			t.Errorf("Verify(%q) err = %v, want ErrMalformed", c, err)
		}
	}
	if _, err := HashWith("x", Params{}); err == nil {
		t.Error("HashWith accepted zero parameters")
	}
}

// TestGenerate: generated passwords have the stated length and alphabet and
// do not repeat.
func TestGenerate(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		pw, err := Generate()
		if err != nil {
			t.Fatal(err)
		}
		if len(pw) != GeneratedLen || strings.Trim(pw, alphabet) != "" {
			t.Errorf("generated %q", pw)
		}
		if seen[pw] {
			t.Errorf("generated %q twice", pw)
		}
		seen[pw] = true
	}
}
