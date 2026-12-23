package repositories

import "os"

func open(p string) (*os.File, error) { return os.Open(p) }

// own isn't known here, so a closed folder is taken for someone else's.
func own(os.FileInfo) bool { return false }

func closed(os.FileInfo) bool { return false }
