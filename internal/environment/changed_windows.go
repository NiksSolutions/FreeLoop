package environment

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// asIs is how the file at p is. A program can set back when a file was modified; when it was
// last changed in any way Windows keeps too, and shows only to one that has the file open.
func asIs(p string) stamp {
	fi, err := os.Lstat(p)
	if err != nil {
		return stamp{}
	}
	is := stamp{mode: uint64(fi.Mode()) + 1, size: fi.Size(), modified: fi.ModTime().UnixNano()}
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return is
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return is
	}
	defer windows.CloseHandle(h)
	// FILE_BASIC_INFO: when it was created, read, written and changed, and its attributes.
	var info struct {
		times [4]int64
		_     [2]uint32
	}
	if windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))) == nil {
		is.changed = info.times[3]
	}
	return is
}

// mine reports a file of the user's, as those are that a box makes. Of Windows' own rights a
// box changes none, so a folder that is closed was closed by somebody else.
func mine(string) bool { return false }
