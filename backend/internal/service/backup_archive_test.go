//go:build unit

package service

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSplitBackupFile_ReassemblesExactBytes(t *testing.T) {
	backupTempDir(t)
	src := []byte("0123456789abcdefg")
	parts, err := planBackupParts(bytes.NewReader(src), int64(len(src)), 5, "backups/example")
	require.NoError(t, err)
	require.Len(t, parts, 4)

	var got bytes.Buffer
	for i, part := range parts {
		require.Equal(t, i+1, part.Index)
		require.LessOrEqual(t, part.SizeBytes, int64(5))
		require.Equal(t, fmt.Sprintf("backups/example/payload.part-%06d", i+1), part.S3Key)
		data := src[got.Len() : got.Len()+int(part.SizeBytes)]
		require.Equal(t, fmt.Sprintf("%x", sha256.Sum256(data)), part.SHA256)
		got.Write(data)
	}
	require.Equal(t, []byte("0123456789abcdefg"), got.Bytes())
}

func backupTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	return dir
}

func TestSplitBackupFile_RemovesEarlierPartsOnFailure(t *testing.T) {
	dir := backupTempDir(t)
	parts, err := planBackupParts(strings.NewReader("abcd"), 6, 3, "backup")
	require.ErrorContains(t, err, "read backup part 2")
	require.Nil(t, parts)
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestSplitBackupFile_RejectsInvalidInput(t *testing.T) {
	_, err := planBackupParts(strings.NewReader("data"), 4, 0, "backup")
	require.ErrorContains(t, err, "backup part size must be positive")

	_, err = planBackupParts(strings.NewReader(""), 0, 5, "backup")
	require.Error(t, err)

	err = (&BackupService{}).uploadBackupArchive(t.Context(), nil, nil, nil, t.TempDir()+"/missing.gz")
	require.Error(t, err)
}
