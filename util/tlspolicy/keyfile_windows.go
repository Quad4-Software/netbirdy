//go:build windows

package tlspolicy

import (
	"fmt"
	"os"
)

// statSecureKeyFile skips the POSIX mode check on Windows; ACLs are the
// access control there and are not expressible in the portable mode bits.
func statSecureKeyFile(path string) (os.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return info, nil
}

// statCertFile stats the certificate file; the certificate is public, so no
// permission check applies beyond being a regular file.
func statCertFile(path string) (os.FileInfo, error) {
	return statSecureKeyFile(path)
}
