package psec

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	model     = syscall.NewLazyDLL(system("processmodel.dll"))
	create    = model.NewProc("CreateProcessSecurityEnvironment")
	support   = model.NewProc("QueryProcessSecurityEnvironmentSupport")
	version   = model.NewProc("IsProcessSecurityEnvironmentVersionSupported")
	closing   = model.NewProc("CloseProcessSecurityEnvironment")
	kernel    = syscall.NewLazyDLL("kernel32.dll")
	initList  = kernel.NewProc("InitializeProcThreadAttributeList")
	update    = kernel.NewProc("UpdateProcThreadAttribute")
	delList   = kernel.NewProc("DeleteProcThreadAttributeList")
	createW   = kernel.NewProc("CreateProcessW")
	createJob = kernel.NewProc("CreateJobObjectW")
	setJob    = kernel.NewProc("SetInformationJobObject")
	assign    = kernel.NewProc("AssignProcessToJobObject")
	endJob    = kernel.NewProc("TerminateJobObject")
	queryJob  = kernel.NewProc("QueryInformationJobObject")
	resume    = kernel.NewProc("ResumeThread")
)

// system is the full path of a library of Windows, so that none from another folder is taken.
func system(name string) string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return root + `\System32\` + name
}

// What Windows can do, as in Supported.
const CanDeny = 1

// Supported says which version of the sandbox this Windows has, and what it can do.
func Supported() (minor uint16, flags uint64, err error) {
	for _, p := range []*syscall.LazyProc{create, support, closing} {
		if err := p.Find(); err != nil {
			return 0, 0, errors.New("this Windows doesn't have the sandbox yet")
		}
	}
	if r, _, _ := support.Call(uintptr(unsafe.Pointer(&flags))); int32(r) < 0 {
		return 0, 0, fmt.Errorf("QueryProcessSecurityEnvironmentSupport: %#x", uint32(r))
	}
	if version.Find() == nil {
		var available byte
		var m uint32
		r, _, _ := version.Call(1, uintptr(unsafe.Pointer(&available)), uintptr(unsafe.Pointer(&m)))
		if int32(r) < 0 || available == 0 {
			return 0, 0, fmt.Errorf("version 1 of the sandbox isn't there: %#x", uint32(r))
		}
		minor = uint16(m)
	}
	return minor, flags, nil
}

// Environment is one sandbox. Every program that is started in it is in the same one, so they reach each other over localhost.
type Environment struct {
	handle uintptr
	job    syscall.Handle
}

func New(s Spec) (*Environment, error) {
	_, flags, err := Supported()
	if err != nil {
		return nil, err
	}
	if len(s.Deny) > 0 && flags&CanDeny == 0 {
		return nil, errors.New("the sandbox of this Windows can't do all that is needed")
	}
	spec := s.Encode(0)
	e := &Environment{}
	if r, _, _ := create.Call(uintptr(unsafe.Pointer(&spec[0])), uintptr(len(spec)), 0, uintptr(unsafe.Pointer(&e.handle))); int32(r) < 0 || e.handle == 0 {
		return nil, fmt.Errorf("Windows didn't make the sandbox (%#x)", uint32(r))
	}
	runtime.KeepAlive(spec)
	if e.job, err = NewJob(); err != nil {
		e.Close()
		return nil, err
	}
	// All that is in it ends when this program does, also when that crashes
	var limits [144]byte                             // JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	*(*uint32)(unsafe.Pointer(&limits[16])) = 0x2000 // KILL_ON_JOB_CLOSE
	const extended = 9
	if ok, _, err := setJob.Call(uintptr(e.job), extended, uintptr(unsafe.Pointer(&limits[0])), unsafe.Sizeof(limits)); ok == 0 {
		e.Close()
		return nil, err
	}
	return e, nil
}

// Close ends everything in it.
func (e *Environment) Close() {
	if e.job != 0 {
		endJob.Call(uintptr(e.job), 1)
		syscall.CloseHandle(e.job)
		e.job = 0
	}
	if e.handle != 0 {
		closing.Call(e.handle)
		e.handle = 0
	}
}

// End ends everything in it, and leaves it there.
func (e *Environment) End() { EndJob(e.job) }

// Command is what to start.
type Command struct {
	Program string // Full path, or "" to let Windows look for the first word of Line
	Line    string // The whole command line. See syscall.EscapeArg
	Dir     string
	Env     []string
	Streams [3]syscall.Handle // Input, output and errors
	Job     syscall.Handle    // Of this command, inside of the one of the environment, or 0. See NewJob
}

type startup struct {
	syscall.StartupInfo
	attributes uintptr
}

// Start starts it. The caller closes the handle of the process.
func (e *Environment) Start(c Command) (process syscall.Handle, pid uint32, err error) {
	line, err := syscall.UTF16FromString(c.Line)
	if err != nil {
		return 0, 0, err
	}
	var program *uint16
	if c.Program != "" {
		if program, err = syscall.UTF16PtrFromString(c.Program); err != nil {
			return 0, 0, err
		}
	}
	dir, err := syscall.UTF16PtrFromString(c.Dir)
	if err != nil {
		return 0, 0, err
	}
	self, _ := syscall.GetCurrentProcess()
	si := startup{}
	streams := [3]syscall.Handle{}
	for i, h := range c.Streams { // Copies that can be passed on, and only to this one
		if err := syscall.DuplicateHandle(self, h, self, &streams[i], 0, true, syscall.DUPLICATE_SAME_ACCESS); err != nil {
			return 0, 0, fmt.Errorf("stream %d: %w", i, err)
		}
		defer syscall.CloseHandle(streams[i])
	}
	si.StdInput, si.StdOutput, si.StdErr = streams[0], streams[1], streams[2]
	si.Flags = syscall.STARTF_USESTDHANDLES
	si.Cb = uint32(unsafe.Sizeof(si))
	var size uintptr
	initList.Call(0, 2, 0, uintptr(unsafe.Pointer(&size)))
	list := make([]uintptr, size/unsafe.Sizeof(size)+1)
	si.attributes = uintptr(unsafe.Pointer(&list[0]))
	if ok, _, err := initList.Call(si.attributes, 2, 0, uintptr(unsafe.Pointer(&size))); ok == 0 {
		return 0, 0, err
	}
	defer delList.Call(si.attributes)
	const environment, handles = 35 | 0x20000, 0x20002
	if ok, _, err := update.Call(si.attributes, 0, environment, uintptr(unsafe.Pointer(&e.handle)), unsafe.Sizeof(e.handle), 0, 0); ok == 0 {
		return 0, 0, fmt.Errorf("the sandbox can't be used for a program: %w", err)
	}
	if ok, _, err := update.Call(si.attributes, 0, handles, uintptr(unsafe.Pointer(&streams[0])), unsafe.Sizeof(streams), 0, 0); ok == 0 {
		return 0, 0, err
	}
	env := block(c.Env)
	const flags = 0x4 | 0x400 | 0x80000 | 0x8000000 // Suspended, Unicode, with attributes, without a window
	var pi syscall.ProcessInformation
	ok, _, err := createW.Call(uintptr(unsafe.Pointer(program)), uintptr(unsafe.Pointer(&line[0])), 0, 0, 1, flags,
		uintptr(unsafe.Pointer(&env[0])), uintptr(unsafe.Pointer(dir)), uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi)))
	runtime.KeepAlive(list)
	runtime.KeepAlive(e)
	if ok == 0 {
		return 0, 0, err
	}
	defer syscall.CloseHandle(pi.Thread)
	for _, job := range []syscall.Handle{e.job, c.Job} {
		if job == 0 {
			continue
		}
		if ok, _, err := assign.Call(uintptr(job), uintptr(pi.Process)); ok == 0 {
			syscall.TerminateProcess(pi.Process, 1)
			syscall.CloseHandle(pi.Process)
			return 0, 0, fmt.Errorf("the program can't be put in the job of its sandbox: %w", err)
		}
	}
	if r, _, err := resume.Call(uintptr(pi.Thread)); int32(r) == -1 {
		syscall.TerminateProcess(pi.Process, 1)
		syscall.CloseHandle(pi.Process)
		return 0, 0, err
	}
	return pi.Process, pi.ProcessId, nil
}

// NewJob is for a command that can be ended with everything that it started. Closing it ends nothing.
func NewJob() (syscall.Handle, error) {
	job, _, err := createJob.Call(0, 0)
	if job == 0 {
		return 0, err
	}
	return syscall.Handle(job), nil
}

// EndJob ends what is in a job.
func EndJob(job syscall.Handle) { endJob.Call(uintptr(job), 1) }

// Started says how many programs have been in a job so far, with those that ended.
func Started(job syscall.Handle) uint32 {
	var info [12]uint32 // JOBOBJECT_BASIC_ACCOUNTING_INFORMATION
	const basic, total = 1, 9
	queryJob.Call(uintptr(job), basic, uintptr(unsafe.Pointer(&info[0])), unsafe.Sizeof(info), 0)
	return info[total]
}

// Identity is the SID of the environment that a process is in. Something outside can be opened for it, such as a pipe.
func Identity(process syscall.Handle) (string, error) {
	var t syscall.Token
	if err := syscall.OpenProcessToken(process, syscall.TOKEN_QUERY, &t); err != nil {
		return "", err
	}
	defer t.Close()
	const containerSid = 31 // TokenAppContainerSid
	var n uint32
	syscall.GetTokenInformation(t, containerSid, nil, 0, &n)
	if n == 0 {
		return "", errors.New("the program isn't in a sandbox")
	}
	data := make([]uintptr, n/uint32(unsafe.Sizeof(uintptr(0)))+1)
	if err := syscall.GetTokenInformation(t, containerSid, (*byte)(unsafe.Pointer(&data[0])), n, &n); err != nil {
		return "", err
	}
	sid := *(**syscall.SID)(unsafe.Pointer(&data[0]))
	if sid == nil {
		return "", errors.New("the program isn't in a sandbox")
	}
	return sid.String()
}

// block is the form that Windows wants: sorted, and each name once. The last one counts.
func block(env []string) (out []uint16) {
	byName := map[string]string{}
	for _, e := range env {
		if name, _, ok := strings.Cut(e, "="); ok && name != "" && !strings.Contains(e, "\x00") {
			byName[strings.ToUpper(name)] = e
		}
	}
	names := []string{}
	for n := range byName {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		out = append(append(out, utf16.Encode([]rune(byName[n]))...), 0)
	}
	if len(out) == 0 {
		out = append(out, 0)
	}
	return append(out, 0)
}
