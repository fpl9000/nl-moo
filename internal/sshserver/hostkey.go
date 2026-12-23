// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package sshserver

// This file makes and loads the server's SSH host key (design §9.2, "The
// host key is made once"). A client remembers the host key of each server
// it has connected to, and warns loudly when it changes, because a changed
// key is what a man-in-the-middle attack looks like. So the key is made the
// first time the server starts and kept at the path named by
// ssh_host_key, beside the database unless the operator says otherwise
// (§14.4), and every later start reads it back.

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh"
)

// LoadOrCreateHostKey returns the host key saved at path, first making a
// new Ed25519 key and saving it there, in the OpenSSH private key format
// that ssh-keygen also writes, if there is no file at path. created
// reports whether the key was made now. The file is written readable by
// its owner alone (on Windows, where file modes mean little, it inherits
// the folder's permissions), and an existing file is never overwritten.
func LoadOrCreateHostKey(path string) (key ssh.Signer, created bool, err error) {
	if path == "" {
		return nil, false, errors.New("ssh_host_key is empty, so there is nowhere to keep the SSH host key")
	}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		key, err := ssh.ParsePrivateKey(data)
		if err != nil {
			return nil, false, fmt.Errorf("reading the SSH host key %s: %w", path, err)
		}
		return key, false, nil
	case !errors.Is(err, fs.ErrNotExist):
		return nil, false, fmt.Errorf("reading the SSH host key: %w", err)
	}

	// No key yet: make one.
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, false, fmt.Errorf("making an SSH host key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "nl-moo host key")
	if err != nil {
		return nil, false, fmt.Errorf("making an SSH host key: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, fmt.Errorf("making the folder of the SSH host key: %w", err)
	}
	// O_EXCL: if another process made the file since the read above, fail
	// rather than replace a key that clients may already have seen.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("saving the SSH host key: %w", err)
	}
	if _, err := f.Write(pem.EncodeToMemory(block)); err != nil {
		f.Close()
		os.Remove(path) // a half-written key would stop every later start
		return nil, false, fmt.Errorf("saving the SSH host key: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return nil, false, fmt.Errorf("saving the SSH host key: %w", err)
	}
	key, err = ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, false, err
	}
	return key, true, nil
}
