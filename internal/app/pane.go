package app

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/Kouroxsh/Terrat/internal/pty"
	"github.com/Kouroxsh/Terrat/internal/terminal"
)

type tabTitleMsg struct {
	paneID int
	title  string
}

// Pane is one shell session: a PTY, the terminal it draws into, and the
// goroutines that connect them.
type Pane struct {
	history    timeline
	eraseEpoch uint64
	remote     remote
	badge      Rect
	ID         int
	Title      string
	Term       *terminal.Terminal
	PTY        *pty.TerminalPTY
	// cols and rows are the size the terminal and PTY were last set to.
	cols, rows int
	ctx        context.Context
	cancel     context.CancelFunc
	closeOnce  sync.Once
	HasBell    bool

	wg   sync.WaitGroup
	done chan struct{}

	mu        sync.Mutex
	exitState *os.ProcessState
	exitCode  int
	// lastCwd is the shell's working directory as last seen while it was
	// alive. Once the shell exits its cwd is gone with it, and this is
	// what reopening its tab or restoring its layout can still use.
	lastCwd string
}

// noteCwd remembers a working directory seen while the shell was alive.
func (t *Pane) noteCwd(dir string) {
	if dir == "" {
		return
	}
	t.mu.Lock()
	t.lastCwd = dir
	t.mu.Unlock()
}

// knownCwd is the shell's working directory now, or the last one seen
// before it exited.
func (t *Pane) knownCwd() string {
	if t.PTY != nil {
		if dir := t.PTY.GetCwd(); dir != "" {
			t.noteCwd(dir)
			return dir
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastCwd
}

func (t *Pane) Done() <-chan struct{} {
	return t.done
}

func (t *Pane) ExitCode() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.exitCode
}

func (t *Pane) ExitState() *os.ProcessState {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.exitState
}

func (t *Pane) Close() {
	t.closeOnce.Do(func() {
		if t.cancel != nil {
			t.cancel()
		}
		if t.PTY != nil {
			_ = t.PTY.Close()
		}
	})
}

func createPane(
	ctx context.Context,
	id int,
	dir string,
	cols, rows int,
	pixelWidth, pixelHeight uint16,
	th *terminal.Theme,
	tabExitNotifyCh chan<- int,
	ptyDataNotifyCh chan<- int,
	tabTitleNotifyCh chan<- tabTitleMsg,
	customCmd ...string,
) (*Pane, error) {
	pMaster, err := pty.StartIn(dir, uint16(cols), uint16(rows), pixelWidth, pixelHeight, customCmd...)
	if err != nil {
		return nil, err
	}

	t := terminal.New(cols, rows)
	t.SetTheme(th)

	initialTitle := "bash"
	if pMaster != nil && pMaster.ShellName() != "" {
		initialTitle = pMaster.ShellName()
	}

	tabCtx, tabCancel := context.WithCancel(ctx)

	tab := &Pane{
		ID:       id,
		Title:    initialTitle,
		Term:     t,
		PTY:      pMaster,
		cols:     cols,
		rows:     rows,
		ctx:      tabCtx,
		cancel:   tabCancel,
		exitCode: -1,
		done:     make(chan struct{}),
		lastCwd:  dir,
	}
	tab.wg.Add(4)
	go func() {
		tab.wg.Wait()
		close(tab.done)
	}()

	go func() {
		defer tab.wg.Done()
		state, _ := tab.PTY.Wait()
		tab.mu.Lock()
		tab.exitState = state
		if state != nil {
			tab.exitCode = state.ExitCode()
		} else {
			tab.exitCode = -1
		}
		tab.mu.Unlock()
		tab.Close()
		select {
		case tabExitNotifyCh <- id:
		case <-ctx.Done():
		}
	}()

	go func() {
		defer tab.wg.Done()
		buf := make([]byte, 8192)
		var cwdChecked time.Time
		for {
			n, readErr := tab.PTY.Read(buf)
			if n > 0 {
				_, _ = tab.Term.Write(buf[:n])
				// After the grid write, so a finished command's
				// captured output includes this chunk. A no-op
				// while Rewind is off.
				feedRewindPane(tab, buf[:n])
				// Output usually follows a command, so this is when the
				// shell may have changed directory. Throttled: a busy
				// pane should not stat /proc for every chunk.
				if time.Since(cwdChecked) > 250*time.Millisecond {
					cwdChecked = time.Now()
					tab.noteCwd(tab.PTY.GetCwd())
				}
				select {
				case ptyDataNotifyCh <- id:
				default:
				}
			}
			if readErr != nil {
				break
			}
		}

		tab.Term.Flush()

		_ = tab.PTY.CloseFile()
	}()

	go func() {
		defer tab.wg.Done()
		for {
			select {
			case <-tab.ctx.Done():
				return
			case title, ok := <-t.TitleChan:
				if !ok {
					return
				}
				select {
				case tabTitleNotifyCh <- tabTitleMsg{paneID: id, title: title}:
				case <-tab.ctx.Done():
					return
				}
			}
		}
	}()

	go func() {
		defer tab.wg.Done()
		for {
			select {
			case <-tab.ctx.Done():
				return
			case resp, ok := <-t.ResponseChan:
				if !ok {
					return
				}
				if len(resp) > 0 {
					writePTY(tab.PTY, resp)
				}
			}
		}
	}()

	return tab, nil
}
