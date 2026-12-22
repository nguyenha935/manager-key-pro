//go:build !windows

package dia

import "golang.org/x/sys/unix"

func cònTrống(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	// Bavail là phần người thường dùng được, không gồm phần chừa riêng cho root.
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}
