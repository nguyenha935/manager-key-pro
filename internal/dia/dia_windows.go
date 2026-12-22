package dia

import "golang.org/x/sys/windows"

func cònTrống(dir string) (uint64, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var trống uint64
	if err = windows.GetDiskFreeSpaceEx(p, &trống, nil, nil); err != nil {
		return 0, err
	}
	return trống, nil
}
