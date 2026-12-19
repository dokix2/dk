package rpc

import (
	"context"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// An inherited blocking stdin can stay inside read(2) after Close on another
// goroutine. Poll the pipe alongside a wakeup descriptor, without changing the
// caller's file flags, polling on a timer, or leaving a reader goroutine behind.
type cancellableFile struct {
	ctx  context.Context
	file *os.File
	wake *os.File
}

func (s cancellableFile) wait(events int16) error {
	fds := [2]unix.PollFd{
		{Fd: int32(s.file.Fd()), Events: events},
		{Fd: int32(s.wake.Fd()), Events: unix.POLLIN},
	}
	for {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		_, err := unix.Poll(fds[:], -1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		if err := s.ctx.Err(); err != nil {
			return err
		}
		if fds[0].Revents&unix.POLLNVAL != 0 {
			return os.ErrClosed
		}
		if fds[0].Revents != 0 {
			return nil
		}
	}
}

func (s cancellableFile) Read(data []byte) (int, error) {
	if err := s.wait(unix.POLLIN); err != nil {
		return 0, err
	}
	return s.file.Read(data)
}
func (s cancellableFile) Write(data []byte) (int, error) {
	// POSIX guarantees atomic writes of at least 512 bytes to pipes. Do not
	// enter a blocking multi-megabyte write when a client stops consuming.
	written := 0
	for written < len(data) {
		if err := s.wait(unix.POLLOUT); err != nil {
			return written, err
		}
		n, err := s.file.Write(data[written:min(len(data), written+512)])
		written += n
		if err != nil {
			return written, err
		}
		if n == 0 {
			return written, io.ErrShortWrite
		}
	}
	return written, nil
}

// WatchStreams makes inherited pipes interruptible for both dk connect and
// the one-shot CLI client. The caller must defer release on success.
func WatchStreams(ctx context.Context, in io.Reader, out io.Writer) (io.Reader, io.Writer, func(), error) {
	if ctx.Done() == nil {
		return in, out, func() {}, nil
	}
	var wake, signal *os.File
	var err error
	src, inputFile := in.(*os.File)
	dst, outputFile := out.(*os.File)
	if inputFile || outputFile {
		wake, signal, err = os.Pipe()
		if err != nil {
			return nil, nil, nil, err
		}
		if inputFile {
			if info, e := src.Stat(); e == nil && !info.Mode().IsRegular() {
				in = cancellableFile{ctx, src, wake}
			}
		}
		if outputFile {
			if info, e := dst.Stat(); e == nil && info.Mode()&os.ModeNamedPipe != 0 {
				out = cancellableFile{ctx, dst, wake}
			}
		}
	}
	stop := context.AfterFunc(ctx, func() {
		if signal != nil {
			_ = signal.Close()
		}
		if c, ok := in.(io.Closer); ok && !inputFile {
			_ = c.Close()
		}
		if c, ok := out.(io.Closer); ok && !outputFile {
			_ = c.Close()
		}
	})
	return in, out, func() {
		stop()
		if wake != nil {
			_ = wake.Close()
			_ = signal.Close()
		}
	}, nil
}
