package session

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/Kouroxsh/Terrat/internal/pty"
	"golang.org/x/sys/unix"
)

// This file is the detach/reattach session server: a long-lived process
// holds the PTYs, clients (the terminal window) attach over a unix socket,
// detach by disconnecting, and reattach later to the same shells.
//
// What reattach restores: the live processes themselves (the whole point),
// plus a replay of the last RingBytes of raw output so a fresh terminal
// emulator can reconstruct the screen, plus a SIGWINCH nudge so
// full-screen apps redraw. What it does not restore: scrollback older
// than the ring, and terminal modes whose escape sequences have scrolled
// out of the ring. That is the same trade-off tmux makes with its history
// limit, and it is why the persisted State (scrollback text) remains
// useful alongside the server.
//
// Security: the socket is code execution as the user. The parent directory
// is created 0700, the socket is chmod 0600, and every connection's peer
// uid (SO_PEERCRED) must match the server's. Do not weaken any of these.

// ProtocolVersion is the wire protocol version. Client and server must
// match exactly; there is no negotiation in v1.
const ProtocolVersion = 1

const (
	defaultRingBytes   = 256 << 10
	defaultMaxSessions = 64
	maxFrameBytes      = 1 << 20
	outputChunk        = 32 << 10
	clientQueueFrames  = 128 // slow consumers past this are disconnected
	requestTimeout     = 30 * time.Second
)

// ErrServerRunning is returned by Server.Listen when another server
// already holds the socket.
var ErrServerRunning = errors.New("session: server already running")

// Frame types. Wire format per frame:
//
//	[1 byte type][4 bytes session id, big endian][4 bytes length][payload]
//
// Control payloads are JSON; input/output payloads are raw bytes.
const (
	msgHello      byte = 1
	msgHelloOK    byte = 2
	msgCreate     byte = 3
	msgCreated    byte = 4
	msgAttach     byte = 5
	msgAttached   byte = 6
	msgDetach     byte = 7
	msgInput      byte = 8
	msgOutput     byte = 9
	msgResize     byte = 10
	msgList       byte = 11
	msgListResult byte = 12
	msgKill       byte = 13
	msgOK         byte = 14
	msgExit       byte = 15
	msgError      byte = 16
)

type frame struct {
	typ     byte
	id      uint32
	payload []byte
}

func writeFrame(w io.Writer, f frame) error {
	var hdr [9]byte
	hdr[0] = f.typ
	binary.BigEndian.PutUint32(hdr[1:5], f.id)
	binary.BigEndian.PutUint32(hdr[5:9], uint32(len(f.payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(f.payload) > 0 {
		_, err := w.Write(f.payload)
		return err
	}
	return nil
}

func readFrame(r io.Reader) (frame, error) {
	var hdr [9]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return frame{}, err
	}
	n := binary.BigEndian.Uint32(hdr[5:9])
	if n > maxFrameBytes {
		return frame{}, fmt.Errorf("session: frame of %d bytes exceeds limit %d", n, maxFrameBytes)
	}
	f := frame{typ: hdr[0], id: binary.BigEndian.Uint32(hdr[1:5])}
	if n > 0 {
		f.payload = make([]byte, n)
		if _, err := io.ReadFull(r, f.payload); err != nil {
			return frame{}, err
		}
	}
	return f, nil
}

func jsonFrame(typ byte, id uint32, v any) frame {
	data, _ := json.Marshal(v)
	return frame{typ: typ, id: id, payload: data}
}

func errorFrame(id uint32, err error) frame {
	return jsonFrame(msgError, id, map[string]string{"error": err.Error()})
}

// asyncErrorFrame is for failures of fire-and-forget frames (input). The
// high bit on the id keeps the client from mistaking it for the response
// to an unrelated outstanding request.
func asyncErrorFrame(id uint32, err error) frame {
	return errorFrame(id|1<<31, err)
}

// CreateRequest starts a new session. Empty Command means the default
// shell; zero Cols/Rows mean 80x24.
type CreateRequest struct {
	Cols        int      `json:"cols,omitempty"`
	Rows        int      `json:"rows,omitempty"`
	PixelWidth  int      `json:"pixel_width,omitempty"`
	PixelHeight int      `json:"pixel_height,omitempty"`
	Cwd         string   `json:"cwd,omitempty"`
	Command     []string `json:"command,omitempty"`
}

type sizeRequest struct {
	Cols        int `json:"cols,omitempty"`
	Rows        int `json:"rows,omitempty"`
	PixelWidth  int `json:"pixel_width,omitempty"`
	PixelHeight int `json:"pixel_height,omitempty"`
}

// SessionInfo describes one server-held session.
type SessionInfo struct {
	ID              uint32    `json:"id"`
	Cwd             string    `json:"cwd,omitempty"`
	Command         []string  `json:"command,omitempty"`
	Cols            int       `json:"cols"`
	Rows            int       `json:"rows"`
	CreatedAt       time.Time `json:"created_at"`
	Exited          bool      `json:"exited,omitempty"`
	ExitCode        int       `json:"exit_code,omitempty"` // -1 if killed by a signal
	AttachedClients int       `json:"attached_clients"`
}

// DefaultSocketPath is $XDG_RUNTIME_DIR/terrat/session.sock, falling back
// to /tmp/terrat-<uid>/session.sock. XDG_RUNTIME_DIR is a per-user 0700
// tmpfs cleared at logout, which is exactly a session server's lifetime.
// Note the ~108-byte unix socket path limit on Linux.
func DefaultSocketPath() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "terrat", "session.sock")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("terrat-%d", os.Getuid()), "session.sock")
}

// Server holds PTY sessions and serves clients on a unix socket.
//
//	srv := session.NewServer(path)
//	if err := srv.Listen(); err != nil { ... }
//	go srv.Serve()
//	... srv.Close() kills every session; there is no "stop serving but
//	keep shells" because a server nobody can reach only leaks processes.
type Server struct {
	// RingBytes is how much raw output per session is kept for replay
	// on attach. Set before Listen; zero means 256 KiB.
	RingBytes int
	// MaxSessions caps live+tombstone sessions. Set before Listen;
	// zero means 64.
	MaxSessions int

	path string

	mu       sync.Mutex
	ln       net.Listener
	lockFile *os.File
	sessions map[uint32]*serverSession
	clients  map[*serverClient]bool
	nextID   uint32
	closed   bool
	wg       sync.WaitGroup
}

// NewServer returns a Server that will listen on the unix socket at path.
func NewServer(path string) *Server {
	return &Server{
		path:     path,
		sessions: map[uint32]*serverSession{},
		clients:  map[*serverClient]bool{},
		nextID:   1,
	}
}

// Path returns the socket path.
func (s *Server) Path() string { return s.path }

func (s *Server) ringBytes() int {
	if s.RingBytes > 0 {
		return s.RingBytes
	}
	return defaultRingBytes
}

func (s *Server) maxSessions() int {
	if s.MaxSessions > 0 {
		return s.MaxSessions
	}
	return defaultMaxSessions
}

// Listen binds the socket. A lock file (<path>.lock, flocked) ensures one
// server per socket and makes removing a stale socket file safe: if the
// lock is free, no live server owns the socket, whatever file is there.
func (s *Server) Listen() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln != nil {
		return errors.New("session: server already listening")
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(s.path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return fmt.Errorf("%w at %s", ErrServerRunning, s.path)
		}
		return err
	}
	_ = os.Remove(s.path) // stale socket from a dead server; lock says so
	ln, err := net.Listen("unix", s.path)
	if err != nil {
		syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		lock.Close()
		return err
	}
	if err := os.Chmod(s.path, 0600); err != nil {
		ln.Close()
		syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		lock.Close()
		return err
	}
	s.ln = ln
	s.lockFile = lock
	return nil
}

// Serve accepts clients until Close. Call Listen first.
func (s *Server) Serve() error {
	s.mu.Lock()
	ln := s.ln
	s.mu.Unlock()
	if ln == nil {
		return errors.New("session: Serve called before Listen")
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return nil
			}
			return err
		}
		if !peerIsSelf(conn) {
			conn.Close()
			continue
		}
		c := newServerClient(s, conn)
		s.mu.Lock()
		s.clients[c] = true
		s.mu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			c.serve()
		}()
	}
}

// Close stops serving, disconnects clients and kills every session.
// Idempotent.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln := s.ln
	clients := make([]*serverClient, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	sessions := make([]*serverSession, 0, len(s.sessions))
	for _, sess := range s.sessions {
		sessions = append(sessions, sess)
	}
	s.sessions = map[uint32]*serverSession{}
	lock := s.lockFile
	s.lockFile = nil
	s.mu.Unlock()

	if ln != nil {
		ln.Close()
	}
	for _, c := range clients {
		c.close()
	}
	for _, sess := range sessions {
		sess.pty.Close()
	}
	_ = os.Remove(s.path)
	if lock != nil {
		syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		lock.Close()
	}
	return nil
}

func peerIsSelf(conn net.Conn) bool {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return false
	}
	var cred *unix.Ucred
	var credErr error
	_ = raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	})
	return credErr == nil && cred != nil && int(cred.Uid) == os.Getuid()
}

// --- sessions ---

type serverSession struct {
	id        uint32
	pty       *pty.TerminalPTY
	command   []string
	startCwd  string
	createdAt time.Time

	mu       sync.Mutex
	ring     *ringBuffer
	clients  map[*serverClient]bool
	cols     int
	rows     int
	pixW     int
	pixH     int
	exited   bool
	exitCode int
}

func (s *Server) createSession(req CreateRequest) (*serverSession, error) {
	cols, rows := req.Cols, req.Rows
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	cols = clampRange(cols, 1, 4096)
	rows = clampRange(rows, 1, 4096)
	if len(req.Command) > MaxCommandArgs {
		return nil, fmt.Errorf("session: command has %d args, max %d", len(req.Command), MaxCommandArgs)
	}
	for _, a := range req.Command {
		if len(a) > MaxCommandArgBytes {
			return nil, fmt.Errorf("session: command arg over %d bytes", MaxCommandArgBytes)
		}
	}
	if req.Cwd != "" && !filepath.IsAbs(req.Cwd) {
		return nil, fmt.Errorf("session: cwd %q is not absolute", req.Cwd)
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, errors.New("session: server is closed")
	}
	if len(s.sessions) >= s.maxSessions() {
		s.mu.Unlock()
		return nil, fmt.Errorf("session: already %d sessions, max %d", len(s.sessions), s.maxSessions())
	}
	id := s.nextID
	s.nextID++
	s.mu.Unlock()

	p, err := pty.StartIn(req.Cwd, uint16(cols), uint16(rows),
		uint16(clampRange(req.PixelWidth, 0, 65535)),
		uint16(clampRange(req.PixelHeight, 0, 65535)),
		req.Command...)
	if err != nil {
		return nil, err
	}
	sess := &serverSession{
		id:        id,
		pty:       p,
		command:   append([]string(nil), req.Command...),
		startCwd:  req.Cwd,
		createdAt: time.Now().UTC(),
		ring:      newRingBuffer(s.ringBytes()),
		clients:   map[*serverClient]bool{},
		cols:      cols,
		rows:      rows,
		pixW:      req.PixelWidth,
		pixH:      req.PixelHeight,
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		p.Close()
		return nil, errors.New("session: server is closed")
	}
	s.sessions[id] = sess
	s.mu.Unlock()

	go sess.pump()
	go sess.wait()
	return sess, nil
}

// pump copies PTY output into the ring and to attached clients.
func (sess *serverSession) pump() {
	buf := make([]byte, outputChunk)
	for {
		n, err := sess.pty.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			sess.mu.Lock()
			sess.ring.Write(chunk)
			clients := make([]*serverClient, 0, len(sess.clients))
			for c := range sess.clients {
				clients = append(clients, c)
			}
			sess.mu.Unlock()
			f := frame{typ: msgOutput, id: sess.id, payload: chunk}
			for _, c := range clients {
				c.enqueue(f)
			}
		}
		if err != nil {
			return
		}
	}
}

func (sess *serverSession) wait() {
	state, _ := sess.pty.Wait()
	code := -1
	if state != nil {
		code = state.ExitCode()
	}
	sess.mu.Lock()
	sess.exited = true
	sess.exitCode = code
	clients := make([]*serverClient, 0, len(sess.clients))
	for c := range sess.clients {
		clients = append(clients, c)
	}
	sess.mu.Unlock()
	f := jsonFrame(msgExit, sess.id, map[string]int{"exit_code": code})
	for _, c := range clients {
		c.enqueue(f)
	}
}

func (sess *serverSession) info() SessionInfo {
	sess.mu.Lock()
	info := SessionInfo{
		ID:              sess.id,
		Command:         append([]string(nil), sess.command...),
		Cols:            sess.cols,
		Rows:            sess.rows,
		CreatedAt:       sess.createdAt,
		Exited:          sess.exited,
		ExitCode:        sess.exitCode,
		AttachedClients: len(sess.clients),
	}
	sess.mu.Unlock()
	info.Cwd = sess.pty.GetCwd()
	if info.Cwd == "" {
		info.Cwd = sess.startCwd
	}
	return info
}

// resize applies a new size. With nudge, an unchanged size is toggled by
// one row and back: TIOCSWINSZ with an identical size does not raise
// SIGWINCH, and a reattaching client needs full-screen apps to redraw.
func (sess *serverSession) resize(cols, rows, pixW, pixH int, nudge bool) {
	if cols <= 0 || rows <= 0 {
		return
	}
	cols = clampRange(cols, 1, 4096)
	rows = clampRange(rows, 1, 4096)
	sess.mu.Lock()
	same := cols == sess.cols && rows == sess.rows
	sess.cols, sess.rows, sess.pixW, sess.pixH = cols, rows, pixW, pixH
	exited := sess.exited
	sess.mu.Unlock()
	if exited {
		return
	}
	if same && nudge && rows > 1 {
		_ = sess.pty.Resize(uint16(cols), uint16(rows-1), uint16(pixW), uint16(pixH))
	}
	_ = sess.pty.Resize(uint16(cols), uint16(rows), uint16(pixW), uint16(pixH))
}

// --- server-side client connection ---

type serverClient struct {
	server *Server
	conn   net.Conn
	out    chan frame
	done   chan struct{}

	mu       sync.Mutex
	attached map[uint32]bool
	once     sync.Once
}

func newServerClient(s *Server, conn net.Conn) *serverClient {
	return &serverClient{
		server:   s,
		conn:     conn,
		out:      make(chan frame, clientQueueFrames),
		done:     make(chan struct{}),
		attached: map[uint32]bool{},
	}
}

// enqueue queues a frame for the writer goroutine. A client that cannot
// keep up is disconnected rather than allowed to stall the PTY pump for
// everyone; it can reattach and replay from the ring.
func (c *serverClient) enqueue(f frame) {
	select {
	case c.out <- f:
	case <-c.done:
	default:
		c.close()
	}
}

func (c *serverClient) close() {
	c.once.Do(func() {
		close(c.done)
		c.conn.Close()
	})
}

func (c *serverClient) serve() {
	defer func() {
		c.close()
		c.detachAll()
		c.server.mu.Lock()
		delete(c.server.clients, c)
		c.server.mu.Unlock()
	}()
	go c.writer()

	// First frame must be a hello with our protocol version.
	_ = c.conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	f, err := readFrame(c.conn)
	if err != nil || f.typ != msgHello {
		return
	}
	var hello struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(f.payload, &hello) != nil || hello.Version != ProtocolVersion {
		c.enqueue(errorFrame(0, fmt.Errorf("session: protocol version mismatch, server speaks %d", ProtocolVersion)))
		// Give the writer a moment to flush the error before close.
		time.Sleep(50 * time.Millisecond)
		return
	}
	_ = c.conn.SetReadDeadline(time.Time{})
	c.enqueue(jsonFrame(msgHelloOK, 0, map[string]int{
		"version": ProtocolVersion,
		"pid":     os.Getpid(),
	}))

	for {
		f, err := readFrame(c.conn)
		if err != nil {
			return
		}
		c.handle(f)
	}
}

func (c *serverClient) writer() {
	for {
		select {
		case <-c.done:
			return
		case f := <-c.out:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := writeFrame(c.conn, f); err != nil {
				c.close()
				return
			}
		}
	}
}

func (c *serverClient) session(id uint32) *serverSession {
	c.server.mu.Lock()
	defer c.server.mu.Unlock()
	return c.server.sessions[id]
}

func (c *serverClient) handle(f frame) {
	switch f.typ {
	case msgCreate:
		var req CreateRequest
		if err := json.Unmarshal(f.payload, &req); err != nil {
			c.enqueue(errorFrame(0, err))
			return
		}
		sess, err := c.server.createSession(req)
		if err != nil {
			c.enqueue(errorFrame(0, err))
			return
		}
		c.enqueue(jsonFrame(msgCreated, sess.id, map[string]uint32{"id": sess.id}))

	case msgAttach:
		sess := c.session(f.id)
		if sess == nil {
			c.enqueue(errorFrame(f.id, fmt.Errorf("session: no session %d", f.id)))
			return
		}
		var req sizeRequest
		_ = json.Unmarshal(f.payload, &req)
		c.mu.Lock()
		already := c.attached[f.id]
		c.mu.Unlock()
		if already {
			c.enqueue(errorFrame(f.id, fmt.Errorf("session: already attached to %d", f.id)))
			return
		}
		// Register and queue the replay under the session lock, so live
		// output (which appends to the ring under the same lock) can
		// neither overtake the replay nor be lost/duplicated.
		sess.mu.Lock()
		replay := sess.ring.Snapshot()
		sess.clients[c] = true
		exited, code := sess.exited, sess.exitCode
		for len(replay) > 0 {
			n := min(len(replay), outputChunk)
			c.enqueue(frame{typ: msgOutput, id: sess.id, payload: replay[:n]})
			replay = replay[n:]
		}
		c.enqueue(jsonFrame(msgAttached, sess.id, map[string]any{
			"exited": exited, "exit_code": code,
		}))
		sess.mu.Unlock()
		c.mu.Lock()
		c.attached[f.id] = true
		c.mu.Unlock()
		// Resize after replay is queued: the redraw it triggers is
		// newer than the replay and must arrive after it.
		sess.resize(req.Cols, req.Rows, req.PixelWidth, req.PixelHeight, true)

	case msgDetach:
		c.detach(f.id)
		c.enqueue(frame{typ: msgOK, id: f.id})

	case msgInput:
		sess := c.session(f.id)
		if sess == nil {
			c.enqueue(asyncErrorFrame(f.id, fmt.Errorf("session: no session %d", f.id)))
			return
		}
		sess.mu.Lock()
		exited := sess.exited
		sess.mu.Unlock()
		if exited {
			c.enqueue(asyncErrorFrame(f.id, fmt.Errorf("session: session %d has exited", f.id)))
			return
		}
		if _, err := sess.pty.Write(f.payload); err != nil {
			c.enqueue(asyncErrorFrame(f.id, err))
		}

	case msgResize:
		sess := c.session(f.id)
		if sess == nil {
			c.enqueue(errorFrame(f.id, fmt.Errorf("session: no session %d", f.id)))
			return
		}
		var req sizeRequest
		_ = json.Unmarshal(f.payload, &req)
		// Last resize wins when several clients are attached; there is
		// no attempt to negotiate a shared size.
		sess.resize(req.Cols, req.Rows, req.PixelWidth, req.PixelHeight, false)

	case msgList:
		c.server.mu.Lock()
		infos := make([]SessionInfo, 0, len(c.server.sessions))
		sessions := make([]*serverSession, 0, len(c.server.sessions))
		for _, sess := range c.server.sessions {
			sessions = append(sessions, sess)
		}
		c.server.mu.Unlock()
		for _, sess := range sessions {
			infos = append(infos, sess.info())
		}
		c.enqueue(jsonFrame(msgListResult, 0, infos))

	case msgKill:
		c.server.mu.Lock()
		sess := c.server.sessions[f.id]
		delete(c.server.sessions, f.id)
		c.server.mu.Unlock()
		if sess == nil {
			c.enqueue(errorFrame(f.id, fmt.Errorf("session: no session %d", f.id)))
			return
		}
		sess.pty.Close() // SIGHUP, then SIGTERM/SIGKILL escalation in pty
		c.enqueue(frame{typ: msgOK, id: f.id})

	default:
		c.enqueue(errorFrame(f.id, fmt.Errorf("session: unknown frame type %d", f.typ)))
	}
}

func (c *serverClient) detach(id uint32) {
	if sess := c.session(id); sess != nil {
		sess.mu.Lock()
		delete(sess.clients, c)
		sess.mu.Unlock()
	}
	c.mu.Lock()
	delete(c.attached, id)
	c.mu.Unlock()
}

func (c *serverClient) detachAll() {
	c.mu.Lock()
	ids := make([]uint32, 0, len(c.attached))
	for id := range c.attached {
		ids = append(ids, id)
	}
	c.attached = map[uint32]bool{}
	c.mu.Unlock()
	for _, id := range ids {
		if sess := c.session(id); sess != nil {
			sess.mu.Lock()
			delete(sess.clients, c)
			sess.mu.Unlock()
		}
	}
}

// --- client ---

// Client is one connection to a session server. Requests (Create, Attach,
// List, Kill, Detach) are serialized internally; Write and Resize are
// fire-and-forget and may be called concurrently with anything.
//
// Output and exit callbacks run on the client's reader goroutine: they
// must not block for long, and must not call request methods on the same
// Client (that would deadlock against the response they are blocking).
// Write/Resize from a callback are fine (terminal response sequences
// need exactly that).
type Client struct {
	conn net.Conn

	reqMu   sync.Mutex // one outstanding request
	writeMu sync.Mutex

	mu           sync.Mutex
	pending      chan frame
	attached     map[uint32]bool
	handlers     map[uint32]func([]byte)
	exitHandlers map[uint32]func(int)
	onError      func(error)
	closed       bool

	done chan struct{}
	once sync.Once
}

// Dial connects to the server at socketPath and performs the hello
// handshake. It does not start a server; spawning one (and deciding when)
// is the app's job.
func Dial(socketPath string) (*Client, error) {
	conn, err := net.DialTimeout("unix", socketPath, 5*time.Second)
	if err != nil {
		return nil, err
	}
	c := &Client{
		conn:         conn,
		attached:     map[uint32]bool{},
		handlers:     map[uint32]func([]byte){},
		exitHandlers: map[uint32]func(int){},
		done:         make(chan struct{}),
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if err := writeFrame(conn, jsonFrame(msgHello, 0, map[string]int{"version": ProtocolVersion})); err != nil {
		conn.Close()
		return nil, err
	}
	f, err := readFrame(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if f.typ == msgError {
		conn.Close()
		return nil, frameError(f)
	}
	if f.typ != msgHelloOK {
		conn.Close()
		return nil, fmt.Errorf("session: unexpected handshake frame %d", f.typ)
	}
	_ = conn.SetDeadline(time.Time{})
	go c.reader()
	return c, nil
}

// OnError sets the handler for asynchronous errors (e.g. input sent to an
// exited session). Request failures are returned from the request itself.
func (c *Client) OnError(fn func(error)) {
	c.mu.Lock()
	c.onError = fn
	c.mu.Unlock()
}

// Close disconnects. Sessions keep running on the server; that is the
// point. Attached handlers stop being called.
func (c *Client) Close() error {
	var err error
	c.once.Do(func() {
		c.mu.Lock()
		c.closed = true
		c.mu.Unlock()
		close(c.done)
		err = c.conn.Close()
	})
	return err
}

func (c *Client) reader() {
	for {
		f, err := readFrame(c.conn)
		if err != nil {
			c.Close()
			return
		}
		switch f.typ {
		case msgOutput:
			c.mu.Lock()
			h := c.handlers[f.id]
			c.mu.Unlock()
			if h != nil {
				h(f.payload)
			}
		case msgExit:
			var v struct {
				ExitCode int `json:"exit_code"`
			}
			_ = json.Unmarshal(f.payload, &v)
			c.mu.Lock()
			h := c.exitHandlers[f.id]
			c.mu.Unlock()
			if h != nil {
				h(v.ExitCode)
			}
		case msgError:
			c.mu.Lock()
			pending := c.pending
			onError := c.onError
			c.mu.Unlock()
			if f.id&(1<<31) != 0 {
				pending = nil // async error, not a request response
			}
			if pending != nil {
				select {
				case pending <- f:
					continue
				default:
				}
			}
			if onError != nil {
				onError(frameError(f))
			}
		default: // request responses
			c.mu.Lock()
			pending := c.pending
			c.mu.Unlock()
			if pending != nil {
				select {
				case pending <- f:
				default:
				}
			}
		}
	}
}

func frameError(f frame) error {
	var v struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(f.payload, &v) == nil && v.Error != "" {
		return errors.New(v.Error)
	}
	return errors.New("session: server error")
}

// request sends one frame and waits for its response frame.
func (c *Client) request(f frame) (frame, error) {
	c.reqMu.Lock()
	defer c.reqMu.Unlock()

	resp := make(chan frame, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return frame{}, errors.New("session: client is closed")
	}
	c.pending = resp
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.pending = nil
		c.mu.Unlock()
	}()

	if err := c.send(f); err != nil {
		return frame{}, err
	}
	select {
	case r := <-resp:
		if r.typ == msgError {
			return frame{}, frameError(r)
		}
		return r, nil
	case <-c.done:
		return frame{}, errors.New("session: connection closed")
	case <-time.After(requestTimeout):
		return frame{}, errors.New("session: request timed out")
	}
}

func (c *Client) send(f frame) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return writeFrame(c.conn, f)
}

// Create starts a new session on the server and returns its id. It does
// not attach; output produced before Attach is kept in the ring and
// replayed, so nothing is lost by attaching a moment later.
func (c *Client) Create(req CreateRequest) (uint32, error) {
	r, err := c.request(jsonFrame(msgCreate, 0, req))
	if err != nil {
		return 0, err
	}
	return r.id, nil
}

// Attach registers onOutput/onExit for a session and asks the server to
// replay its ring buffer, then stream live output. Attach returns after
// the replay has been delivered to onOutput. cols/rows resize the PTY
// (with a SIGWINCH nudge if unchanged, so full-screen apps redraw);
// pass 0,0 to leave the size alone. Either callback may be nil.
//
// If the session already exited, onExit is not called for the past exit;
// the returned info says so. (Attach still replays the final output.)
func (c *Client) Attach(id uint32, cols, rows, pixelWidth, pixelHeight int,
	onOutput func([]byte), onExit func(exitCode int)) (SessionInfo, error) {
	c.mu.Lock()
	if c.attached[id] {
		c.mu.Unlock()
		return SessionInfo{}, fmt.Errorf("session: already attached to %d", id)
	}
	c.attached[id] = true
	if onOutput != nil {
		c.handlers[id] = onOutput
	}
	if onExit != nil {
		c.exitHandlers[id] = onExit
	}
	c.mu.Unlock()

	r, err := c.request(jsonFrame(msgAttach, id, sizeRequest{
		Cols: cols, Rows: rows, PixelWidth: pixelWidth, PixelHeight: pixelHeight,
	}))
	if err != nil {
		c.mu.Lock()
		delete(c.attached, id)
		delete(c.handlers, id)
		delete(c.exitHandlers, id)
		c.mu.Unlock()
		return SessionInfo{}, err
	}
	var v struct {
		Exited   bool `json:"exited"`
		ExitCode int  `json:"exit_code"`
	}
	_ = json.Unmarshal(r.payload, &v)
	return SessionInfo{ID: id, Cols: cols, Rows: rows, Exited: v.Exited, ExitCode: v.ExitCode}, nil
}

// Detach stops output for a session; it keeps running on the server.
func (c *Client) Detach(id uint32) error {
	c.mu.Lock()
	delete(c.attached, id)
	delete(c.handlers, id)
	delete(c.exitHandlers, id)
	c.mu.Unlock()
	_, err := c.request(frame{typ: msgDetach, id: id})
	return err
}

// Write sends input to a session's PTY. Fire-and-forget: failures
// (unknown/exited session) arrive via OnError.
func (c *Client) Write(id uint32, data []byte) error {
	for len(data) > 0 {
		n := min(len(data), 64<<10)
		if err := c.send(frame{typ: msgInput, id: id, payload: data[:n]}); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

// Resize sets a session's PTY size. Fire-and-forget.
func (c *Client) Resize(id uint32, cols, rows, pixelWidth, pixelHeight int) error {
	return c.send(jsonFrame(msgResize, id, sizeRequest{
		Cols: cols, Rows: rows, PixelWidth: pixelWidth, PixelHeight: pixelHeight,
	}))
}

// List returns every session on the server, including exited tombstones
// (kept until Kill so their exit code and final output stay available).
func (c *Client) List() ([]SessionInfo, error) {
	r, err := c.request(frame{typ: msgList})
	if err != nil {
		return nil, err
	}
	var infos []SessionInfo
	if err := json.Unmarshal(r.payload, &infos); err != nil {
		return nil, err
	}
	return infos, nil
}

// Kill terminates a session (SIGHUP to its process group, escalating)
// and forgets it. Killing an exited tombstone just forgets it.
func (c *Client) Kill(id uint32) error {
	_, err := c.request(frame{typ: msgKill, id: id})
	return err
}

// --- ring buffer ---

// ringBuffer keeps the newest cap bytes written to it.
type ringBuffer struct {
	buf  []byte
	cap  int
	head int // index of oldest byte when full
	full bool
}

func newRingBuffer(capacity int) *ringBuffer {
	if capacity <= 0 {
		capacity = defaultRingBytes
	}
	return &ringBuffer{cap: capacity}
}

func (r *ringBuffer) Write(p []byte) {
	if len(p) >= r.cap {
		r.buf = append(r.buf[:0], p[len(p)-r.cap:]...)
		r.head = 0
		r.full = true
		return
	}
	if !r.full {
		if len(r.buf)+len(p) <= r.cap {
			r.buf = append(r.buf, p...)
			if len(r.buf) == r.cap {
				r.full = true
			}
			return
		}
		// Fill to cap, then wrap.
		room := r.cap - len(r.buf)
		r.buf = append(r.buf, p[:room]...)
		r.full = true
		r.head = 0
		p = p[room:]
	}
	for _, b := range p {
		r.buf[r.head] = b
		r.head = (r.head + 1) % r.cap
	}
}

// Snapshot returns the buffered bytes, oldest first.
func (r *ringBuffer) Snapshot() []byte {
	if !r.full {
		return append([]byte(nil), r.buf...)
	}
	out := make([]byte, 0, r.cap)
	out = append(out, r.buf[r.head:]...)
	out = append(out, r.buf[:r.head]...)
	return out
}
