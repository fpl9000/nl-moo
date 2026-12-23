// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package sshserver_test

// These are the tests of plan M6b: logins that fail, what an SSH login is
// refused, the wrap width following the window, the host key surviving a
// restart, an SSH login replacing a telnet session, and the line editor of
// a pseudo-terminal session. The M6 transcripts also run over SSH, in
// internal/session's TestTranscripts.

import (
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/fpl9000/nl-moo/internal/sshserver"
	"github.com/fpl9000/nl-moo/internal/testkit"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// within is how long a test waits for something it expects.
const within = 10 * time.Second

// loginTelnet connects a telnet client and logs it in.
func loginTelnet(t *testing.T, srv *testkit.Server, client, player, pw string) *testkit.Client {
	t.Helper()
	c := srv.Dial(t, client, 0)
	must(t, c.Login(player, pw))
	return c
}

// loginSSH connects an SSH client and reads past its login.
func loginSSH(t *testing.T, srv *testkit.Server, client, player, pw string, opt testkit.SSHOptions) *testkit.Client {
	t.Helper()
	c, err := srv.DialSSH(t, client, player, pw, opt)
	must(t, err)
	_, err = c.ReadPastLogin(player)
	must(t, err)
	return c
}

// expect reads the client's next line and compares it.
func expect(t *testing.T, c *testkit.Client, want string) {
	t.Helper()
	got, err := c.Next()
	if err != nil {
		t.Fatalf("%s: want %q: %v", c.Name, want, err)
	}
	if got != want {
		t.Fatalf("%s: got %q, want %q", c.Name, got, want)
	}
}

// quiet checks that a client has read everything the server sent it.
func quiet(t *testing.T, c *testkit.Client) {
	t.Helper()
	must(t, c.Sync())
	if l, err := c.NextBuffered(); err == nil {
		t.Fatalf("%s: expected no output, got %q", c.Name, l)
	}
}

// expectClosed checks that the server has closed the client's connection.
func expectClosed(t *testing.T, c *testkit.Client) {
	t.Helper()
	for {
		l, err := c.Next()
		if err != nil {
			if strings.Contains(err.Error(), "closed") {
				return
			}
			t.Fatalf("%s: expected the connection to close: %v", c.Name, err)
		}
		t.Fatalf("%s: expected the connection to close, got %q", c.Name, l)
	}
}

// TestBadLogins: a wrong password and an unknown player are both refused
// by SSH's own password check, which never says which was wrong, and nobody
// connects.
func TestBadLogins(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	srv.MakePlayer(t, "Fran", "secret", 0)
	srv.MakePlayer(t, "Michelle", "secret2", 0)
	michelle := loginTelnet(t, srv, "michelle", "Michelle", "secret2")

	for _, c := range []struct{ name, user, pw string }{
		{"wrong password", "Fran", "wrong"},
		{"unknown player", "Nobody", "secret"},
		{"empty password", "Fran", ""},
	} {
		if _, err := srv.DialSSH(t, "fran", c.user, c.pw, testkit.SSHOptions{}); !errors.Is(err, testkit.ErrAuth) {
			t.Errorf("%s: got %v, want the login refused", c.name, err)
		}
	}
	quiet(t, michelle) // no "Fran has connected."

	// The right password works, whatever the case of the name, as with
	// connect.
	fran := loginSSH(t, srv, "fran", "fRAN", "secret", testkit.SSHOptions{})
	expect(t, michelle, "Fran has connected.")
	must(t, fran.Send("say hi"))
	must(t, fran.Sync())
	expect(t, fran, `You say, "hi"`)
}

// TestBanner: an SSH session starts with the login banner, AGPL notice and
// source link included, but not the login prompt's list of commands, since
// its player is already connected (§9.2, "Banners appear on both").
func TestBanner(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	srv.MakePlayer(t, "Fran", "secret", 0)
	c, err := srv.DialSSH(t, "fran", "Fran", "secret", testkit.SSHOptions{})
	must(t, err)
	banner, err := c.ReadPastLogin("Fran")
	must(t, err)
	text := strings.Join(banner, "\n")
	for _, want := range []string{"Welcome to NL-MOO.", "GNU Affero General Public License", "github.com/fpl9000/nl-moo"} {
		if !strings.Contains(text, want) {
			t.Errorf("banner lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "connect <name>") {
		t.Errorf("banner lists the login commands:\n%s", text)
	}
}

// TestRefused: an SSH login grants nothing a telnet login does not (§9.2,
// "SSH carries the same plain text"). Port forwarding both ways, running a
// command, a subsystem such as SFTP, agent forwarding and a second session
// on one connection are all refused, and the session that is allowed still
// works afterwards.
func TestRefused(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	srv.MakePlayer(t, "Fran", "secret", 0)
	fran := loginSSH(t, srv, "fran", "Fran", "secret", testkit.SSHOptions{})

	// Local port forwarding ("ssh -L") opens a direct-tcpip channel.
	if c, err := fran.Conn.Dial("tcp", srv.Addr); err == nil {
		c.Close()
		t.Error("a direct-tcpip channel (local port forwarding) was allowed")
	}
	// Remote port forwarding ("ssh -R") is the global tcpip-forward request.
	if ln, err := fran.Conn.Listen("tcp", "127.0.0.1:0"); err == nil {
		ln.Close()
		t.Error("a tcpip-forward request (remote port forwarding) was allowed")
	}
	// One session per connection.
	if s, err := fran.Conn.NewSession(); err == nil {
		s.Close()
		t.Error("a second session on one connection was allowed")
	}
	must(t, fran.Send("say still here"))
	must(t, fran.Sync())
	expect(t, fran, `You say, "still here"`)

	// On a fresh connection: a command, a subsystem and agent forwarding,
	// each refused on a session channel of its own connection, since a
	// refused request ends the connection when no shell has started.
	tries := map[string]func(s *ssh.Session) error{
		"exec":         func(s *ssh.Session) error { return s.Run("look") },
		"sftp":         func(s *ssh.Session) error { return s.RequestSubsystem("sftp") },
		"agent":        func(s *ssh.Session) error { return agent.RequestAgentForwarding(s) },
		"x11":          func(s *ssh.Session) error { return x11(s) },
		"shell twice":  func(s *ssh.Session) error { must(t, s.Shell()); return s.Shell() },
		"pty too late": func(s *ssh.Session) error { must(t, s.Shell()); return s.RequestPty("xterm", 24, 80, nil) },
	}
	for name, try := range tries {
		conn, err := ssh.Dial("tcp", srv.SSHAddr, srv.SSHClientConfig("Fran", "secret"))
		must(t, err)
		s, err := conn.NewSession()
		must(t, err)
		if err := try(s); err == nil {
			t.Errorf("%s was allowed", name)
		}
		conn.Close()
	}
}

// x11 asks for X11 forwarding, which x/crypto/ssh has no helper for.
func x11(s *ssh.Session) error {
	ok, err := s.SendRequest("x11-req", true, ssh.Marshal(struct {
		Single   bool
		Protocol string
		Cookie   string
		Screen   uint32
	}{false, "MIT-MAGIC-COOKIE-1", "00", 0}))
	if err == nil && !ok {
		err = errors.New("refused")
	}
	return err
}

// TestResize: the wrap width is the pseudo-terminal's width, follows each
// resize, and gives way to @option width= (§9.2, "Window size sets the
// default wrap width").
func TestResize(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	srv.MakePlayer(t, "Fran", "secret", 0)
	fran := loginSSH(t, srv, "fran", "Fran", "secret", testkit.SSHOptions{PTY: true, Width: 40})

	help := func() []string {
		t.Helper()
		must(t, fran.Send("help create"))
		must(t, fran.Sync())
		var lines []string
		for {
			l, err := fran.NextBuffered()
			if err != nil {
				return lines
			}
			lines = append(lines, l)
		}
	}
	widest := func(lines []string) int {
		n := 0
		for _, l := range lines {
			n = max(n, len(l))
		}
		return n
	}
	// The same text as the M6 transcript's "help create" at width 40.
	if got := strings.Join(help(), "|"); got != "create <name> <password>||Makes a new player and connects you as|it, when the server allows players to|create themselves. A name is one word of|2 to 20 letters, digits, - and _, not|starting with a digit." {
		t.Errorf("at width 40: %q", got)
	}

	resize := func(w int) {
		t.Helper()
		must(t, fran.Session.WindowChange(24, w))
		// window-change wants no reply, so a request that does is sent
		// after it; the server answers requests in order, so by the
		// answer the resize has been applied.
		_, err := fran.Session.SendRequest("keepalive@openssh.com", true, nil)
		must(t, err)
	}
	resize(120)
	if w := widest(help()); w <= 80 || w > 120 {
		t.Errorf("after a resize to 120 columns the widest line is %d", w)
	}
	// A width of 0 means unknown, and is ignored.
	resize(0)
	if w := widest(help()); w <= 80 || w > 120 {
		t.Errorf("after a resize to 0 columns the widest line is %d", w)
	}
	// @option width= wins over every report.
	must(t, fran.Send("@option width=50"))
	must(t, fran.Sync())
	expect(t, fran, "Lines are now wrapped at 50 columns.")
	resize(200)
	if w := widest(help()); w <= 40 || w > 50 {
		t.Errorf("with @option width=50 and a 200-column window the widest line is %d", w)
	}
}

// TestHostKeyKept: the host key is made once and read back on every later
// start, so returning players' clients see the same key (§9.2, "The host
// key is made once"). cmd/nl-moo's TestServeSSH checks the same across a
// real restart of the server.
func TestHostKeyKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "ssh_host_ed25519_key")
	k1, created, err := sshserver.LoadOrCreateHostKey(path)
	must(t, err)
	if !created {
		t.Error("the first start did not report making a key")
	}
	k2, created, err := sshserver.LoadOrCreateHostKey(path)
	must(t, err)
	if created {
		t.Error("the second start made a new key")
	}
	if !bytes.Equal(k1.PublicKey().Marshal(), k2.PublicKey().Marshal()) {
		t.Error("the host key changed between starts")
	}
	if k1.PublicKey().Type() != ssh.KeyAlgoED25519 {
		t.Errorf("the host key is %s, not Ed25519", k1.PublicKey().Type())
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(path)
		must(t, err)
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("the key file's mode is %v, want 0600", fi.Mode().Perm())
		}
	}
	// A file that is not a key stops the server rather than being
	// replaced, which would change the key players have seen.
	must(t, os.WriteFile(path, []byte("not a key"), 0o600))
	if _, _, err := sshserver.LoadOrCreateHostKey(path); err == nil {
		t.Error("a damaged key file was accepted")
	}
	if b, _ := os.ReadFile(path); string(b) != "not a key" {
		t.Error("a damaged key file was overwritten")
	}
}

// TestReplacesTelnet: one session per player across both listeners (§9.2,
// "One session per player"). An SSH login replaces the player's telnet
// session, which reads "Connected from elsewhere." and is closed, with no
// notice to the room; then a telnet connect replaces the SSH session, which
// is closed with its whole connection.
func TestReplacesTelnet(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	srv.MakePlayer(t, "Fran", "secret", 0)
	srv.MakePlayer(t, "Michelle", "secret2", 0)
	telnetFran := loginTelnet(t, srv, "fran", "Fran", "secret")
	michelle := loginTelnet(t, srv, "michelle", "Michelle", "secret2")
	expect(t, telnetFran, "Michelle has connected.")

	sshFran := loginSSH(t, srv, "laptop", "Fran", "secret", testkit.SSHOptions{PTY: true, Width: 80})
	expect(t, telnetFran, "Connected from elsewhere.")
	expectClosed(t, telnetFran)
	quiet(t, michelle)

	// Output for Fran now reaches the SSH session.
	must(t, michelle.Send("say hello"))
	must(t, michelle.Sync())
	expect(t, michelle, `You say, "hello"`)
	expect(t, sshFran, `Michelle says, "hello"`)
	must(t, sshFran.Send("who"))
	must(t, sshFran.Sync())
	l, _ := sshFran.Next()
	if !strings.HasPrefix(l, "Player") {
		t.Fatalf("who: %q", l)
	}
	sshFran.Next()
	sshFran.Next()
	expect(t, sshFran, "2 players are connected.")

	// And back: telnet replaces SSH, and the SSH connection ends.
	again := srv.Dial(t, "again", 0)
	must(t, again.Send("connect Fran secret"))
	expect(t, sshFran, "Connected from elsewhere.")
	expectClosed(t, sshFran)
	waitClosed(t, sshFran.Conn)
	quiet(t, michelle)
}

// waitClosed waits for an SSH connection to end.
func waitClosed(t *testing.T, conn *ssh.Client) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		conn.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(within):
		t.Fatal("the SSH connection was not closed")
	}
}

// rawPTY is a pseudo-terminal session read byte for byte, for the tests of
// the line editor, which look at exactly what a terminal would be sent.
type rawPTY struct {
	t     *testing.T
	stdin interface{ Write([]byte) (int, error) }
	conn  *ssh.Client

	mu  sync.Mutex
	out bytes.Buffer
	eof bool
}

// dialPTY logs Fran in with an 80-column pseudo-terminal and waits for the
// look at the room that follows the login.
func dialPTY(t *testing.T, srv *testkit.Server) *rawPTY {
	t.Helper()
	conn, err := ssh.Dial("tcp", srv.SSHAddr, srv.SSHClientConfig("Fran", "secret"))
	must(t, err)
	t.Cleanup(func() { conn.Close() })
	s, err := conn.NewSession()
	must(t, err)
	must(t, s.RequestPty("xterm", 24, 80, ssh.TerminalModes{}))
	stdin, err := s.StdinPipe()
	must(t, err)
	stdout, err := s.StdoutPipe()
	must(t, err)
	must(t, s.Shell())
	p := &rawPTY{t: t, stdin: stdin, conn: conn}
	go func() {
		buf := make([]byte, 1024)
		for {
			n, err := stdout.Read(buf)
			p.mu.Lock()
			p.out.Write(buf[:n])
			if err != nil {
				p.eof = true
			}
			p.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	p.waitFor("You see")
	p.waitFor("here.\r\n")
	return p
}

// waitFor waits until the output so far holds want, and returns the
// output from just after it, discarding everything up to that point.
func (p *rawPTY) waitFor(want string) {
	p.t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		s := p.out.String()
		if i := strings.Index(s, want); i >= 0 {
			p.out.Next(i + len(want))
			p.mu.Unlock()
			return
		}
		eof := p.eof
		p.mu.Unlock()
		if eof {
			p.t.Fatalf("the session ended waiting for %q; output %q", want, s)
		}
		time.Sleep(5 * time.Millisecond)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.t.Fatalf("waiting for %q; output %q", want, p.out.String())
}

// typ sends keystrokes.
func (p *rawPTY) typ(keys string) {
	p.t.Helper()
	_, err := p.stdin.Write([]byte(keys))
	must(p.t, err)
}

// TestLineEditor: through a pseudo-terminal the server echoes what is
// typed, edits the line, redraws a half-typed line when output arrives,
// keeps a history, and cleans what reaches the parser (§9.2, "SSH terminals
// get line editing in the server").
func TestLineEditor(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	srv.MakePlayer(t, "Fran", "secret", 0)
	srv.MakePlayer(t, "Michelle", "secret2", 0)
	michelle := loginTelnet(t, srv, "michelle", "Michelle", "secret2")
	p := dialPTY(t, srv)
	expect(t, michelle, "Fran has connected.")

	// Echo, then the command's output.
	p.typ("look\r")
	p.waitFor("look\r\nfirst room\r\n")

	// Backspace takes back a character before the line is sent.
	p.typ("say helxx\x7f\x7flo\r")
	expect(t, michelle, `Fran says, "hello"`)

	// A half-typed line is drawn again after output arrives.
	p.typ("say wait for i")
	p.waitFor("say wait for i")
	must(t, michelle.Send("say now"))
	must(t, michelle.Sync())
	expect(t, michelle, `You say, "now"`)
	p.waitFor(`Michelle says, "now"` + "\r\n")
	p.waitFor("say wait for i")
	p.typ("t\r")
	expect(t, michelle, `Fran says, "wait for it"`)

	// Up-arrow brings back the last line.
	p.typ("\x1b[A\r")
	expect(t, michelle, `Fran says, "wait for it"`)

	// Ctrl-C is ignored rather than ending the session, and a byte that is
	// not UTF-8 neither stops the line nor holds back the rest of it. (It
	// reaches the parser as U+FFFD, which TestReadLineReplacesInvalid
	// checks; say's message template drops U+FFFD, as it has since M5.)
	p.typ("say a\x03b\xffc\r")
	expect(t, michelle, `Fran says, "abc"`)

	// Ctrl-D on an empty line ends the session, as a hang-up does: the
	// room hears it, and the SSH connection ends.
	p.typ("\x04")
	expect(t, michelle, "Fran has disconnected.")
	done := make(chan struct{})
	go func() {
		p.conn.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(within):
		t.Fatal("the SSH connection was not closed after Ctrl-D")
	}
}

// TestPlainLines: a client that asks for no pseudo-terminal, such as
// "ssh -T", gets no echo and plain CR LF lines.
func TestPlainLines(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	srv.MakePlayer(t, "Fran", "secret", 0)
	conn, err := ssh.Dial("tcp", srv.SSHAddr, srv.SSHClientConfig("Fran", "secret"))
	must(t, err)
	defer conn.Close()
	s, err := conn.NewSession()
	must(t, err)
	stdin, err := s.StdinPipe()
	must(t, err)
	var out syncBuffer
	s.Stdout = &out
	must(t, s.Shell())
	stdin.Write([]byte("look\nquit\n"))
	// Wait returns once the session has ended and its output has been
	// copied to out.
	done := make(chan struct{})
	go func() {
		s.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(within):
		t.Fatal("the session did not end after quit")
	}
	got := out.String()
	if !strings.Contains(got, "*** Connected ***\r\nfirst room\r\n") || !strings.HasSuffix(got, "*** Disconnected ***\r\n") {
		t.Errorf("output %q", got)
	}
	if strings.Contains(got, "look\r\n") {
		t.Errorf("the typed line was echoed: %q", got)
	}
}

// syncBuffer is a bytes.Buffer safe to write from one goroutine and read
// from another.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// TestTimeouts: a connection that never finishes the handshake, and one
// that logs in but never asks for a shell, are closed after the timeout.
func TestTimeouts(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{SSHTimeout: 300 * time.Millisecond})
	srv.MakePlayer(t, "Fran", "secret", 0)

	nc, err := net.Dial("tcp", srv.SSHAddr)
	must(t, err)
	defer nc.Close()
	nc.SetReadDeadline(time.Now().Add(within))
	buf := make([]byte, 256)
	for {
		if _, err := nc.Read(buf); err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				t.Fatal("a silent connection was not closed")
			}
			break // closed by the server
		}
	}

	c, err := srv.DialSSH(t, "fran", "Fran", "secret", testkit.SSHOptions{NoShell: true})
	must(t, err)
	waitClosed(t, c.Conn)
}

// TestShutdown: closing the server tells an SSH player it is shutting down
// and ends the connection.
func TestShutdown(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	srv.MakePlayer(t, "Fran", "secret", 0)
	fran := loginSSH(t, srv, "fran", "Fran", "secret", testkit.SSHOptions{})
	srv.Close()
	expect(t, fran, "*** The server is shutting down. ***")
	expectClosed(t, fran)
	waitClosed(t, fran.Conn)
}
