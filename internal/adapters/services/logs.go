package services

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dokix2/dk/internal/service"
	"golang.org/x/sys/unix"
)

const logLimit = 128 << 10

// Never use an imported log path as a general file reader. The parser limits
// it to Library/Logs, and every component is opened without following links.
func (a Adapter) openLog(path string, create bool) (*os.File, error) {
	f := file{root: a.paths.Home, path: path}
	dir, e := f.parent(create)
	if errors.Is(e, os.ErrNotExist) && !create {
		return nil, nil
	}
	if e != nil {
		return nil, service.ErrLogs
	}
	defer dir.Close()
	flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	if create {
		flags |= unix.O_CREAT
	}
	fd, e := unix.Openat(int(dir.Fd()), filepath.Base(path), flags, 0600)
	if errors.Is(e, unix.ENOENT) && !create {
		return nil, nil
	}
	if e != nil {
		return nil, service.ErrLogs
	}
	in := os.NewFile(uintptr(fd), path)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Mode&0022 != 0 {
		in.Close()
		return nil, service.ErrLogs
	}
	return in, nil
}

func (a Adapter) prepareLogs(o service.Observation) error {
	for _, path := range o.LogPaths {
		f, e := a.openLog(path, true)
		if e != nil {
			return e
		}
		f.Close()
	}
	return nil
}

func tail(source string, b []byte, lines int, truncated bool) service.Log {
	if len(b) > logLimit {
		b = b[len(b)-logLimit:]
		truncated = true
	}
	end := len(b)
	if end > 0 && b[end-1] == '\n' {
		end--
	}
	for i := end - 1; i >= 0; i-- {
		if b[i] == '\n' {
			lines--
			if lines == 0 {
				b = b[i+1:]
				truncated = true
				break
			}
		}
	}
	return service.Log{Source: source, Text: strings.ToValidUTF8(string(b), "�"), Truncated: truncated}
}

func (a Adapter) Logs(ctx context.Context, r service.Record, lines int) ([]service.Log, error) {
	d, e := a.disk(r)
	if e != nil {
		return nil, e
	}
	if a.system == "linux" {
		name := r.Label + ".service"
		raw, e := a.run(ctx, "/usr/bin/journalctl", "--user", "--unit="+name, "--no-pager", "--quiet", "--output=cat", "--lines="+strconv.Itoa(lines))
		if e != nil {
			return nil, service.ErrLogs
		}
		return []service.Log{tail(name, raw, lines, false)}, nil
	}
	logs := []service.Log{}
	for _, path := range d.obs.LogPaths {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		f, e := a.openLog(path, false)
		if e != nil {
			return nil, e
		}
		if f == nil {
			logs = append(logs, service.Log{Source: path})
			continue
		}
		size, e := f.Seek(0, io.SeekEnd)
		if e != nil {
			f.Close()
			return nil, service.ErrLogs
		}
		raw, e := io.ReadAll(io.NewSectionReader(f, max(0, size-logLimit), min(size, logLimit)))
		f.Close()
		if e != nil {
			return nil, service.ErrLogs
		}
		logs = append(logs, tail(path, raw, lines, size > logLimit))
	}
	return logs, nil
}
