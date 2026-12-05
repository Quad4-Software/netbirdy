//go:build !windows

package tlspolicy

import (
	"fmt"
	"os"
	"syscall"
)

// statSecureKeyFile stats path without following a final symlink and refuses
// files that are not owned by root (or the daemon user) or readable by group or others. The daemon
// reads these files as root, so a key another user can read or replace must
// not be presented.
func statSecureKeyFile(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symlink, refusing to follow it", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, fmt.Errorf("cannot inspect ownership of %s", path)
	}
	euid := uint32(os.Geteuid())
	if stat.Uid != 0 && stat.Uid != euid {
		return nil, fmt.Errorf("%s must be owned by root or the daemon user", path)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s must not be readable by group or others", path)
	}
	return info, nil
}

// statCertFile stats the certificate file. The certificate is public key
// material, so ownership and mode bits are not enforced, but it must still be
// a real file rather than a symlink another user can retarget.
func statCertFile(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symlink, refusing to follow it", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return info, nil
}
