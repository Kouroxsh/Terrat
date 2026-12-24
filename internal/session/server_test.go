package session

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// collector accumulates PTY output from a client callback.
type collector struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *collector) write(p []byte) {
	c.mu.Lock()
	c.buf.Write(p)
	c.mu.Unlock()
}

func (c *collector) contains(s string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Contains(c.buf.String(), s)
}

func (c *collector) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

func startServer(t *testing.T) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.sock")
	srv := NewServer(path)
	if err := srv.Listen(); err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	t.Cleanup(func() { srv.Close() })
	return srv, path
}

func dial(t *testing.T, path string) *Client {
	t.Helper()
	c, err := Dial(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestServerDetachReattach(t *testing.T) {
	_, path := startServer(t)

	// Socket is owner-only.
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0600 {
		t.Errorf("socket perms = %o, want 600", fi.Mode().Perm())
	}

	c1 := dial(t, path)
	id, err := c1.Create(CreateRequest{
		Cols: 80, Rows: 24, Cwd: "/tmp",
		Command: []string{"/bin/sh"},
	})
	if err != nil {
		t.Fatal(err)
	}
	out1 := &collector{}
	if _, err := c1.Attach(id, 80, 24, 0, 0, out1.write, nil); err != nil {
		t.Fatal(err)
	}
	if err := c1.Write(id, []byte("echo marker-$((6*7))\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "shell output", func() bool { return out1.contains("marker-42") })

	// Detach by disconnecting entirely; the shell must keep running.
	c1.Close()
	time.Sleep(50 * time.Millisecond)

	c2 := dial(t, path)
	infos, err := c2.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || infos[0].ID != id || infos[0].Exited {
		t.Fatalf("List after detach = %+v", infos)
	}
	if infos[0].Cwd != "/tmp" {
		t.Errorf("session cwd = %q, want /tmp", infos[0].Cwd)
	}

	// Reattach: ring replay delivers the earlier output, and the same
	// shell answers new input.
	out2 := &collector{}
	if _, err := c2.Attach(id, 80, 24, 0, 0, out2.write, nil); err != nil {
		t.Fatal(err)
	}
	if !out2.contains("marker-42") {
		t.Errorf("replay missing earlier output, got %q", out2.String())
	}
	if err := c2.Write(id, []byte("echo again-$((1+1))\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "output after reattach", func() bool { return out2.contains("again-2") })

	// Resize reaches the PTY.
	if err := c2.Resize(id, 100, 40, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := c2.Write(id, []byte("stty size\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "stty size 40 100", func() bool { return out2.contains("40 100") })

	// Kill removes it.
	if err := c2.Kill(id); err != nil {
		t.Fatal(err)
	}
	infos, err = c2.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 0 {
		t.Errorf("List after kill = %+v", infos)
	}
}

func TestServerExitTombstone(t *testing.T) {
	_, path := startServer(t)
	c := dial(t, path)
	id, err := c.Create(CreateRequest{Command: []string{"/bin/sh", "-c", "echo bye; exit 3"}})
	if err != nil {
		t.Fatal(err)
	}
	out := &collector{}
	exited := make(chan int, 1)
	info, err := c.Attach(id, 80, 24, 0, 0, out.write, func(code int) { exited <- code })
	if err != nil {
		t.Fatal(err)
	}
	// Either the exit arrives via callback, or it already happened and
	// Attach reported it. Both must give code 3, and replay has "bye".
	if info.Exited {
		if info.ExitCode != 3 {
			t.Errorf("attach exit code = %d, want 3", info.ExitCode)
		}
	} else {
		select {
		case code := <-exited:
			if code != 3 {
				t.Errorf("exit callback code = %d, want 3", code)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no exit callback")
		}
	}
	waitFor(t, "final output replay", func() bool { return out.contains("bye") })

	infos, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || !infos[0].Exited || infos[0].ExitCode != 3 {
		t.Errorf("tombstone = %+v", infos)
	}
	// Input to an exited session surfaces via OnError, not a hang.
	errs := make(chan error, 1)
	c.OnError(func(err error) { errs <- err })
	if err := c.Write(id, []byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-errs:
	case <-time.After(5 * time.Second):
		t.Fatal("no async error for input to exited session")
	}
	if err := c.Kill(id); err != nil {
		t.Fatal(err)
	}
}

func TestServerMultipleClients(t *testing.T) {
	_, path := startServer(t)
	c1 := dial(t, path)
	c2 := dial(t, path)
	id, err := c1.Create(CreateRequest{Command: []string{"/bin/sh"}})
	if err != nil {
		t.Fatal(err)
	}
	out1, out2 := &collector{}, &collector{}
	if _, err := c1.Attach(id, 80, 24, 0, 0, out1.write, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c2.Attach(id, 80, 24, 0, 0, out2.write, nil); err != nil {
		t.Fatal(err)
	}
	// Double attach on one client is rejected.
	if _, err := c1.Attach(id, 80, 24, 0, 0, out1.write, nil); err == nil {
		t.Error("double attach accepted")
	}
	if err := c1.Write(id, []byte("echo both-$((2*3))\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "output on client 1", func() bool { return out1.contains("both-6") })
	waitFor(t, "output on client 2", func() bool { return out2.contains("both-6") })

	// Detaching one leaves the other streaming.
	if err := c2.Detach(id); err != nil {
		t.Fatal(err)
	}
	if err := c1.Write(id, []byte("echo solo-$((3*3))\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "solo output", func() bool { return out1.contains("solo-9") })
	time.Sleep(100 * time.Millisecond)
	if out2.contains("solo-9") {
		t.Error("detached client still receiving output")
	}
}

func TestServerAlreadyRunningAndStaleSocket(t *testing.T) {
	srv, path := startServer(t)

	second := NewServer(path)
	if err := second.Listen(); !errors.Is(err, ErrServerRunning) {
		t.Errorf("second Listen err = %v, want ErrServerRunning", err)
	}

	// After Close, the socket file is gone and a new server can take over.
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	third := NewServer(path)
	if err := third.Listen(); err != nil {
		t.Fatalf("Listen after close: %v", err)
	}
	go third.Serve()
	defer third.Close()
	c := dial(t, path)
	if infos, err := c.List(); err != nil || len(infos) != 0 {
		t.Errorf("fresh server List = %+v, %v", infos, err)
	}
}

func TestServerUnknownSession(t *testing.T) {
	_, path := startServer(t)
	c := dial(t, path)
	if _, err := c.Attach(4242, 80, 24, 0, 0, func([]byte) {}, nil); err == nil {
		t.Error("attach to unknown session accepted")
	}
	if err := c.Kill(4242); err == nil {
		t.Error("kill of unknown session accepted")
	}
}

func TestRingBuffer(t *testing.T) {
	r := newRingBuffer(8)
	r.Write([]byte("abc"))
	if got := string(r.Snapshot()); got != "abc" {
		t.Errorf("snapshot = %q", got)
	}
	r.Write([]byte("defghij")) // wraps: keeps newest 8
	if got := string(r.Snapshot()); got != "cdefghij" {
		t.Errorf("snapshot = %q, want cdefghij", got)
	}
	r.Write([]byte("0123456789ABCDEF")) // larger than cap
	if got := string(r.Snapshot()); got != "89ABCDEF" {
		t.Errorf("snapshot = %q, want 89ABCDEF", got)
	}
	r.Write([]byte("x"))
	if got := string(r.Snapshot()); got != "9ABCDEFx" {
		t.Errorf("snapshot = %q, want 9ABCDEFx", got)
	}
}
