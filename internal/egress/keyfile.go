package egress

import (
	"errors"
	"os"
)

// LoadHMACKeyFile loads a raw 32-byte key from a regular, non-symlink file
// that is readable by its owner only. The caller owns and must clear the bytes.
func LoadHMACKeyFile(path string) ([]byte, error) {
	if path == "" {
		return nil, errors.New("egress: HMAC key path is required")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("egress: HMAC key path must be a regular file, not a symlink")
	}
	if info.Mode().Perm()&0o077 != 0 || info.Mode().Perm()&0o400 == 0 {
		return nil, errors.New("egress: HMAC key file must be owner-readable and inaccessible to group/other")
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		clear(key)
		return nil, errors.New("egress: HMAC key file must contain exactly 32 raw bytes")
	}
	return key, nil
}
