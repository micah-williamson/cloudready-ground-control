package terminals

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
)

// The parts of macOS that are only about text are here, so that they are tested on every system.

var errOther = errors.New("the system says something else about a process than expected")

// programIn reads the path of the program from what macOS says about the start of a process (kern.procargs2): the number of arguments, that path, zeros,
// the arguments and then the environment. The system only gives all of it at once. For most programs, nothing after the path is looked at.
func programIn(data []byte) (string, error) {
	if len(data) < 4 {
		return "", errOther
	}
	path, _, ok := bytes.Cut(data[4:], []byte{0})
	if !ok {
		return "", errOther
	}
	return string(path), nil
}

// argumentsIn reads the arguments. The environment is left alone: there are more secrets in it than anywhere else.
func argumentsIn(data []byte) ([]string, error) {
	path, err := programIn(data)
	if err != nil {
		return nil, err
	}
	count, rest := int(binary.NativeEndian.Uint32(data)), bytes.TrimLeft(data[4+len(path):], "\x00")
	if count < 1 || count > len(rest) {
		return nil, errOther
	}
	var arguments []string
	for range count {
		one, after, ok := bytes.Cut(rest, []byte{0})
		if !ok {
			return nil, errOther
		}
		arguments, rest = append(arguments, string(one)), after
	}
	return arguments, nil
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
