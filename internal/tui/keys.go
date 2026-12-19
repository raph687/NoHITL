package tui

import (
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

const escSeqTimeout = 30 * time.Millisecond

type KeySource interface {
	IsTTY() bool
	ReadKey(timeout time.Duration) string
	Close() error
}

type KeyReader struct {
	fd       int
	isTTY    bool
	oldState *term.State
	ch       <-chan byte
	done     chan struct{}
	closeMu  sync.Mutex
	closed   bool
	eof      bool
	pending  []byte
}

func NewKeyReader(f *os.File) (*KeyReader, error) {
	if f == nil {
		return &KeyReader{fd: -1}, nil
	}
	fd := int(f.Fd())
	if !term.IsTerminal(fd) {
		return &KeyReader{fd: -1}, nil
	}

	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return nil, err
	}
	// Preserve newline translation on shared PTY stdout and OS signal delivery (Ctrl+C).
	if tio, err := unix.IoctlGetTermios(fd, ioctlReadTermios); err == nil {
		tio.Oflag |= unix.OPOST | unix.ONLCR
		tio.Lflag |= unix.ISIG
		_ = unix.IoctlSetTermios(fd, ioctlWriteTermios, tio)
	}

	return &KeyReader{
		fd:       fd,
		isTTY:    true,
		oldState: oldState,
	}, nil
}

func NewReaderKeySource(r io.Reader) *KeyReader {
	ch := make(chan byte, 64)
	done := make(chan struct{})
	go func() {
		defer close(ch)
		var buf [1]byte
		for {
			n, err := r.Read(buf[:])
			if n > 0 {
				select {
				case ch <- buf[0]:
				case <-done:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return &KeyReader{
		fd:    -1,
		isTTY: true,
		ch:    ch,
		done:  done,
	}
}

func (k *KeyReader) IsTTY() bool {
	return k != nil && k.isTTY && !k.eof
}

func (k *KeyReader) ReadKey(timeout time.Duration) string {
	if k == nil || !k.isTTY {
		return ""
	}
	b, ok := k.readByte(timeout)
	if !ok {
		return ""
	}
	switch b {
	case 0x1b:
		b2, ok := k.readByte(escSeqTimeout)
		if !ok {
			return "ESC"
		}
		if b2 != '[' {
			k.pending = append(k.pending, b2)
			return "ESC"
		}
		b3, ok := k.readByte(escSeqTimeout)
		if !ok {
			return "ESC"
		}
		switch b3 {
		case 'C':
			return "RIGHT"
		case 'D':
			return "LEFT"
		default:
			return "ESC"
		}
	case '\r', '\n':
		return "ENTER"
	case 0x03:
		return "q"
	default:
		return strings.ToLower(string([]byte{b}))
	}
}

func (k *KeyReader) Close() error {
	if k == nil {
		return nil
	}
	k.closeMu.Lock()
	defer k.closeMu.Unlock()
	if k.closed {
		return nil
	}
	k.closed = true
	if k.done != nil {
		close(k.done)
	}
	if k.fd >= 0 && k.oldState != nil {
		return term.Restore(k.fd, k.oldState)
	}
	return nil
}

func (k *KeyReader) readByte(timeout time.Duration) (byte, bool) {
	if len(k.pending) > 0 {
		b := k.pending[0]
		k.pending = k.pending[1:]
		return b, true
	}
	if k.ch != nil {
		return k.readFromChan(timeout)
	}
	if k.fd < 0 {
		return 0, false
	}
	return pollFDByte(k.fd, timeout)
}

func (k *KeyReader) readFromChan(timeout time.Duration) (byte, bool) {
	if k.eof {
		return 0, false
	}
	if timeout <= 0 {
		select {
		case b, ok := <-k.ch:
			if !ok {
				k.eof = true
				return 0, false
			}
			return b, true
		default:
			return 0, false
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case b, ok := <-k.ch:
		if !ok {
			k.eof = true
			return 0, false
		}
		return b, true
	case <-timer.C:
		return 0, false
	}
}

func pollFDByte(fd int, timeout time.Duration) (byte, bool) {
	ms := int(timeout / time.Millisecond)
	if ms < 0 {
		ms = 0
	}
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	n, err := unix.Poll(fds, ms)
	if err != nil || n <= 0 || fds[0].Revents&unix.POLLIN == 0 {
		return 0, false
	}
	var buf [1]byte
	rn, err := unix.Read(fd, buf[:])
	if err != nil || rn != 1 {
		return 0, false
	}
	return buf[0], true
}
