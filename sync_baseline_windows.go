package main

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
)

func openSyncBaselineFile(path string) (*os.File, error) {
	// Local drive paths only. Network shares and device namespaces are not
	// included in this unvalidated native synchronization boundary.
	vol := filepath.VolumeName(path)
	if len(vol) != 2 || vol[1] != ':' || strings.HasPrefix(path, `\\`) {
		return nil, errors.New("Synchronization baseline requires a local disk file")
	}
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, e
	}
	typ, typeErr := windows.GetFileType(h)
	if typeErr != nil || typ != windows.FILE_TYPE_DISK {
		windows.CloseHandle(h)
		return nil, errors.New("Synchronization baseline requires a local disk file")
	}
	f := os.NewFile(uintptr(h), path)
	var info windows.ByHandleFileInformation
	if e = windows.GetFileInformationByHandle(h, &info); e != nil {
		f.Close()
		return nil, e
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		f.Close()
		return nil, errors.New("Synchronization baseline requires a regular file")
	}
	return f, nil
}
