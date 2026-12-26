package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
)

const defaultBackupPartSizeBytes int64 = 4 * 1024 * 1024 * 1024

// BackupPart 描述一个 gzip 字节分卷。
type BackupPart struct {
	Index     int    `json:"index"`
	S3Key     string `json:"s3_key"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256,omitempty"`
}

// planBackupParts hashes the archive in order. Uploads reuse the same open
// file so the complete plan can be saved before any object reaches storage.
func planBackupParts(src io.Reader, remaining, partSize int64, root string) ([]BackupPart, error) {
	if partSize <= 0 {
		return nil, errors.New("backup part size must be positive")
	}
	if remaining <= 0 {
		return nil, errors.New("backup archive is empty")
	}
	var parts []BackupPart
	for index := 1; remaining > 0; index++ {
		hash := sha256.New()
		written, err := io.CopyN(hash, src, min(remaining, partSize))
		if err != nil {
			return nil, fmt.Errorf("read backup part %d: %w", index, err)
		}
		parts = append(parts, BackupPart{
			Index:     index,
			S3Key:     fmt.Sprintf("%s/payload.part-%06d", root, index),
			SizeBytes: written,
			SHA256:    hex.EncodeToString(hash.Sum(nil)),
		})
		remaining -= written
	}
	return parts, nil
}

func cleanupBackupFiles(paths ...string) error {
	var errs []error
	for _, path := range paths {
		if path == "" {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove %s: %w", path, err))
		}
	}
	return errors.Join(errs...)
}
