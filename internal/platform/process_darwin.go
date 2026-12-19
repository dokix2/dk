package platform

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func observeExit(pid int) error {
	// Wait for the leader without consuming its exit status. Darwin may
	// report ESRCH if a short-lived process exits before registration.
	if queue, err := unix.Kqueue(); err == nil {
		unix.CloseOnExec(queue)
		change := []unix.Kevent_t{{
			Ident: uint64(pid), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT,
		}}
		var events [1]unix.Kevent_t
		for {
			if _, err := unix.Kevent(queue, change, events[:], nil); err != unix.EINTR {
				break
			}
		}
		_ = unix.Close(queue)
	}
	// Never rely on ESRCH alone. Check the kernel's record of our own
	// leader, including when registration raced with exit or failed.
	const zombie = 5 // SZOMB in sys/proc.h
	for {
		info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		if int(info.Proc.P_pid) != pid || int(info.Eproc.Ppid) != os.Getpid() || int(info.Eproc.Pgid) != pid {
			return unix.ECHILD
		}
		if info.Proc.P_stat == zombie {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
}
