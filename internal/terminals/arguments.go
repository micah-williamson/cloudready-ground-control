package terminals

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
)

// The parts of macOS that are only about text are here, so that they are tested on every system.

// parameters reads what macOS says about the start of a process (kern.procargs2): the number of arguments, the path of the program, zeros, the arguments and
// then the environment. That one is left alone: there are more secrets in it than anywhere else.
func parameters(data []byte) (program string, arguments []string, err error) {
	cut := errors.New("the system says something else about a process than expected")
	if len(data) < 4 {
		return "", nil, cut
	}
	count := int(binary.NativeEndian.Uint32(data))
	path, rest, ok := bytes.Cut(data[4:], []byte{0})
	if !ok || count < 1 || count > len(rest) {
		return "", nil, cut
	}
	rest = bytes.TrimLeft(rest, "\x00")
	for range count {
		one, after, ok := bytes.Cut(rest, []byte{0})
		if !ok {
			return "", nil, cut
		}
		arguments, rest = append(arguments, string(one)), after
	}
	return string(path), arguments, nil
}

// folderIn finds the folder in what "lsof -d cwd -Fn" says: one line for each field, with a letter for what it is.
func folderIn(said string) (string, error) {
	for line := range strings.Lines(said) {
		if path, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "n/"); ok {
			return "/" + path, nil
		}
	}
	return "", errors.New("lsof doesn't say in which folder it is")
}
