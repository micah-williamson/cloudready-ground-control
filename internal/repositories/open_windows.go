package repositories

import (
	"os"

	"golang.org/x/sys/windows"
)

func open(p string) (*os.File, error) { return os.Open(p) }

// own isn't known here, so a closed folder is taken for someone else's.
func own(os.FileInfo) bool { return false }

func closed(os.FileInfo) bool { return false }

// Mine says whether something belongs to the person who runs this, and not to another user of the computer. What an administrator made can belong to all
// administrators together. Those can open everything anyway.
func Mine(path string) bool {
	is, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := is.Owner()
	if err != nil || owner == nil {
		return false
	}
	me, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && owner.Equals(me.User.Sid) || owner.IsWellKnown(windows.WinBuiltinAdministratorsSid)
}
