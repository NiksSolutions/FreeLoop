package environment

import "golang.org/x/sys/windows"

// fileNames is which file is at p and how many names it has (hard links), none for what is not a
// regular file. Windows tells that only to one that has the file open.
func fileNames(p string) (id fileID, names int) {
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return id, 0
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return id, 0
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return id, 0
	}
	return fileID{uint64(info.VolumeSerialNumber), uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)}, int(info.NumberOfLinks)
}
