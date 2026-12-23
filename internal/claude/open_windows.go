package claude

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows"
)

const nonblock = 0

// followed is a path without links, of a file or folder that is there. It also follows junctions, which filepath.EvalSymlinks leaves as they are, and
// which a command can make without any rights.
func followed(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	const all = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	// Without FILE_FLAG_OPEN_REPARSE_POINT, this opens where the links lead. The backup flag is what opens folders
	file, err := windows.CreateFile(name, 0, all, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(file)
	buffer := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(file, &buffer[0], uint32(len(buffer)), 0)
	if err != nil {
		return "", err
	}
	if n >= uint32(len(buffer)) {
		return "", errors.New("the path is too long")
	}
	full := windows.UTF16ToString(buffer[:n])
	if share, ok := strings.CutPrefix(full, `\\?\UNC\`); ok {
		return `\\` + share, nil
	}
	return strings.TrimPrefix(full, `\\?\`), nil
}
