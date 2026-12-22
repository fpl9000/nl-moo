// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package password hashes and checks players' passwords with argon2id (design
// §13.4), and generates random passwords for the cases where the server
// chooses one: nl-moo init when it is not run from a terminal (§12.1), and
// @make-player without a password (§9.2).
//
// A hash is stored as one string in the encoding that most argon2
// implementations share (often called the PHC string format):
//
//	$argon2id$v=19$m=65536,t=3,p=4$<salt>$<hash>
//
// where m is the memory cost in KiB, t the number of passes, p the degree of
// parallelism, and the salt and hash are unpadded standard base64. Because
// the cost parameters travel with each hash, they can be raised later
// without invalidating the passwords already stored: Verify uses whatever
// parameters the stored string names.
//
// Nothing in this package logs or keeps a password; the caller must not
// either (§9.2, "Passwords").
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Params are argon2id's cost parameters.
type Params struct {
	Memory  uint32 // memory cost, in KiB
	Time    uint32 // number of passes over the memory
	Threads uint8  // degree of parallelism
	SaltLen uint32 // bytes of random salt
	KeyLen  uint32 // bytes of hash output
}

// DefaultParams are the second recommended setting of RFC 9106 (the argon2
// specification), section 4: 64 MiB of memory, three passes and four lanes,
// with a 16-byte salt and a 32-byte hash. Hashing takes a few tens of
// milliseconds, which is nothing for a login and a great deal for someone
// guessing passwords against a stolen database.
var DefaultParams = Params{Memory: 64 * 1024, Time: 3, Threads: 4, SaltLen: 16, KeyLen: 32}

// ErrMalformed: a stored hash that is not in the encoding Hash produces.
var ErrMalformed = errors.New("malformed password hash")

// b64 is unpadded standard base64, the alphabet the PHC string format uses.
var b64 = base64.RawStdEncoding

// Hash returns the encoded argon2id hash of pw with DefaultParams and a new
// random salt.
func Hash(pw string) (string, error) {
	return HashWith(pw, DefaultParams)
}

// HashWith is Hash with chosen parameters. Tests use cheaper ones so that
// they run quickly; the server always uses DefaultParams.
func HashWith(pw string, p Params) (string, error) {
	if p.Memory == 0 || p.Time == 0 || p.Threads == 0 || p.SaltLen == 0 || p.KeyLen == 0 {
		return "", fmt.Errorf("password: invalid argon2id parameters %+v", p)
	}
	salt := make([]byte, p.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("password: reading random salt: %w", err)
	}
	key := argon2.IDKey([]byte(pw), salt, p.Time, p.Memory, p.Threads, p.KeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.Memory, p.Time, p.Threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Verify reports whether pw is the password that encoded was made from. It
// returns an error only when encoded is malformed; a wrong password is
// (false, nil). The comparison takes the same time whichever byte differs,
// so its timing does not reveal how close a guess was.
func Verify(pw, encoded string) (bool, error) {
	p, salt, want, err := decode(encoded)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(pw), salt, p.Time, p.Memory, p.Threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// maxMemory bounds the memory cost Verify accepts, 4 GiB, so that a damaged
// or hostile hash string cannot make the server try to allocate far more.
const maxMemory = 4 * 1024 * 1024

// decode parses an encoded hash into its parameters, salt and key.
func decode(encoded string) (Params, []byte, []byte, error) {
	// "$argon2id$v=19$m=...,t=...,p=...$salt$key" splits on "$" into an
	// empty first field and five more.
	f := strings.Split(encoded, "$")
	if len(f) != 6 || f[0] != "" || f[1] != "argon2id" {
		return Params{}, nil, nil, fmt.Errorf("%w: not an argon2id hash", ErrMalformed)
	}
	var version int
	if _, err := fmt.Sscanf(f[2], "v=%d", &version); err != nil || version != argon2.Version {
		return Params{}, nil, nil, fmt.Errorf("%w: unsupported argon2 version %q", ErrMalformed, f[2])
	}
	var p Params
	if n, err := fmt.Sscanf(f[3], "m=%d,t=%d,p=%d", &p.Memory, &p.Time, &p.Threads); err != nil || n != 3 {
		return Params{}, nil, nil, fmt.Errorf("%w: bad parameters %q", ErrMalformed, f[3])
	}
	if p.Memory == 0 || p.Memory > maxMemory || p.Time == 0 || p.Threads == 0 {
		return Params{}, nil, nil, fmt.Errorf("%w: parameters out of range %q", ErrMalformed, f[3])
	}
	// Sscanf accepts "m=1,t=1,p=1junk"; insist on the canonical spelling.
	if f[3] != fmt.Sprintf("m=%d,t=%d,p=%d", p.Memory, p.Time, p.Threads) {
		return Params{}, nil, nil, fmt.Errorf("%w: bad parameters %q", ErrMalformed, f[3])
	}
	salt, err := b64.DecodeString(f[4])
	if err != nil || len(salt) == 0 {
		return Params{}, nil, nil, fmt.Errorf("%w: bad salt", ErrMalformed)
	}
	key, err := b64.DecodeString(f[5])
	if err != nil || len(key) == 0 {
		return Params{}, nil, nil, fmt.Errorf("%w: bad hash", ErrMalformed)
	}
	return p, salt, key, nil
}

// alphabet is the characters a generated password is made of: lower-case
// letters and digits, leaving out 0, 1, l and o, which are easy to misread
// when the password is copied from a screen. It has 32 characters, so each
// one carries exactly 5 bits.
const alphabet = "abcdefghijkmnpqrstuvwxyz23456789"

// GeneratedLen is the length of a generated password: 20 characters of 5
// bits each, 100 bits in all, far beyond guessing.
const GeneratedLen = 20

// Generate returns a new random password of GeneratedLen characters from
// alphabet, read from the operating system's secure random source.
func Generate() (string, error) {
	buf := make([]byte, GeneratedLen)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("password: reading random bytes: %w", err)
	}
	// 256 is a multiple of 32, so taking each byte modulo 32 picks every
	// character with exactly the same probability.
	for i, b := range buf {
		buf[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(buf), nil
}
