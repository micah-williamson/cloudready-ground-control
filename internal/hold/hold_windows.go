package hold

import (
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"
)

func Hook() {}

func Around(_ string, argv []string) []string { return argv }

// Held is a job. The system ends all that is in it when its last handle closes, which also happens when Ground Control crashes.
type Held struct {
	job  syscall.Handle
	once sync.Once
}

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	create   = kernel32.NewProc("CreateJobObjectW")
	set      = kernel32.NewProc("SetInformationJobObject")
	assign   = kernel32.NewProc("AssignProcessToJobObject")
)

// JOBOBJECT_EXTENDED_LIMIT_INFORMATION
type limits struct {
	perProcess, perJob   int64
	flags                uint32
	least, most          uintptr
	processes            uint32
	affinity             uintptr
	priority, scheduling uint32
	io                   [6]uint64
	memory               [4]uintptr
}

func Prepare(cmd *exec.Cmd) (*Held, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
	job, _, err := create.Call(0, 0)
	if job == 0 {
		return nil, fmt.Errorf("no job for the agent: %w", err)
	}
	const extended, killOnClose = 9, 0x2000
	l := limits{flags: killOnClose}
	if ok, _, err := set.Call(job, extended, uintptr(unsafe.Pointer(&l)), unsafe.Sizeof(l)); ok == 0 {
		syscall.CloseHandle(syscall.Handle(job))
		return nil, fmt.Errorf("no job for the agent: %w", err)
	}
	return &Held{job: syscall.Handle(job)}, nil
}

func (h *Held) Started(cmd *exec.Cmd) error {
	const setQuota, terminate = 0x100, 0x1
	process, err := syscall.OpenProcess(setQuota|terminate, false, uint32(cmd.Process.Pid))
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(process)
	if ok, _, err := assign.Call(uintptr(h.job), uintptr(process)); ok == 0 {
		return err
	}
	return nil
}

func (h *Held) End() { h.once.Do(func() { syscall.CloseHandle(h.job) }) }
