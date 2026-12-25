package storageRelated

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"fyne.io/fyne/v2"
)

var customStorageDir = ""

// SetStorageDir overrides the storage directory path (called once from main.go).
func SetStorageDir(path string) {
	customStorageDir = path
}

// GetStorageDir returns the app's storage directory path.
// It can be overridden via SetStorageDir for testing.
func GetStorageDir() string {
	if customStorageDir != "" {
		return customStorageDir
	}
	return fyne.CurrentApp().Storage().RootURI().Path()
}

// SanitizeBankName 清洗用户输入的题库名称，使其可以安全地用作存储文件名的单个片段
// （存储 key、影子文件名如 "{名称}_错题集.json" 等），防止路径穿越与文件名注入：
//   - 路径分隔符（/ 与 \）替换为 "_"，杜绝目录逃逸；
//   - 控制字符（含 NUL、换行等）直接去除；
//   - 连续的 ".." 折叠为 "."，消除残留的穿越片段；
//   - 去除首尾空白。
//
// 若输入为空或清洗后为空（如仅由非法字符组成），返回空字符串，由调用方按无效名称处理。
func SanitizeBankName(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		switch {
		case r == '/' || r == '\\':
			b.WriteRune('_')
		case unicode.IsControl(r):
			// 丢弃控制字符
		default:
			b.WriteRune(r)
		}
	}
	cleaned := strings.TrimSpace(b.String())
	// 纵深防御：分隔符已替换后理论上不会再穿越，仍折叠 ".." 避免生成怪异名称。
	for strings.Contains(cleaned, "..") {
		cleaned = strings.ReplaceAll(cleaned, "..", ".")
	}
	return cleaned
}

// SecuredStorageFile wraps payload data and its SHA-256 checksum for integrity verification.
// Deprecated legacy shape: Data was json.RawMessage, which encoding/json compacts on write
// (stripping insignificant whitespace), so the stored bytes no longer matched the hashed
// bytes. Kept only for reading pre-existing files.
type SecuredStorageFile struct {
	Data     json.RawMessage `json:"data"`
	Checksum string          `json:"checksum"`
}

// securedStorageFileV2 stores the payload base64-encoded so it round-trips byte-exact
// and the checksum can be verified strictly.
type securedStorageFileV2 struct {
	DataB64  string `json:"data_b64"`
	Checksum string `json:"checksum"`
}

// AtomicWriteFileWithChecksum atomically writes data to absolutePath with checksum protection.
// Implements 7.1.1 (Atomic storage via temp file + rename) and 7.1.2 (Checksum verification).
func AtomicWriteFileWithChecksum(absolutePath string, data []byte) error {
	dir := filepath.Dir(absolutePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	// Compute SHA-256 checksum over the exact payload bytes.
	hash := sha256.Sum256(data)
	checksumStr := hex.EncodeToString(hash[:])

	secured := securedStorageFileV2{
		DataB64:  base64.StdEncoding.EncodeToString(data),
		Checksum: checksumStr,
	}

	containerBytes, err := json.Marshal(secured)
	if err != nil {
		return err
	}

	// Create temp file in the same directory for atomic rename
	tmpFile, err := os.CreateTemp(dir, "atomic-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()

	success := false
	defer func() {
		tmpFile.Close()
		if !success {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmpFile.Write(containerBytes); err != nil {
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}

	if err := os.Rename(tmpName, absolutePath); err != nil {
		return err
	}
	success = true
	return nil
}

// ReadFileWithChecksum reads a file, verifies its checksum if applicable, and returns raw data.
// V2 (base64) files are verified strictly; legacy RawMessage files keep lenient warn-only
// behaviour because their stored bytes were compacted after hashing; unsecured files fall back.
func ReadFileWithChecksum(absolutePath string) ([]byte, error) {
	bytesData, err := os.ReadFile(absolutePath)
	if err != nil {
		return nil, err
	}

	var securedV2 securedStorageFileV2
	if err := json.Unmarshal(bytesData, &securedV2); err == nil && securedV2.Checksum != "" && securedV2.DataB64 != "" {
		payload, decErr := base64.StdEncoding.DecodeString(securedV2.DataB64)
		if decErr != nil {
			return nil, fmt.Errorf("storage payload decode failed for %s: %w", filepath.Base(absolutePath), decErr)
		}
		hash := sha256.Sum256(payload)
		if expected := hex.EncodeToString(hash[:]); expected != securedV2.Checksum {
			slog.Error("storage checksum mismatch, refusing corrupted file", "path", absolutePath, "expected", expected, "got", securedV2.Checksum)
			return nil, fmt.Errorf("storage checksum mismatch for %s: file is corrupted or tampered", filepath.Base(absolutePath))
		}
		return payload, nil
	}

	var secured SecuredStorageFile
	if err := json.Unmarshal(bytesData, &secured); err == nil && secured.Checksum != "" && len(secured.Data) > 0 {
		hash := sha256.Sum256(secured.Data)
		expectedChecksum := hex.EncodeToString(hash[:])
		if expectedChecksum != secured.Checksum {
			slog.Warn("legacy storage checksum mismatch (compacted payload), serving with caution", "path", absolutePath)
		}
		return secured.Data, nil
	}

	// Fallback for legacy un-secured JSON files
	return bytesData, nil
}

// CleanupExpiredStorageFiles cleans up temporary atomic files older than 24 hours.
// Implements 7.3.1 (Expired data cleanup).
func CleanupExpiredStorageFiles() {
	storageDir := GetStorageDir()
	entries, err := os.ReadDir(storageDir)
	if err != nil {
		return
	}

	cutoff := time.Now().Add(-24 * time.Hour)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if filepath.Ext(name) == ".tmp" || (len(name) >= 7 && name[:7] == "atomic-") {
			info, err := entry.Info()
			if err == nil && info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(storageDir, name))
				slog.Info("cleaned up expired temp storage file", "name", name)
			}
		}
	}
}

// CheckStorageSpace checks if available storage space is sufficient or logs warnings.
// Implements 7.3.2 (Storage space monitoring and alerts).
func CheckStorageSpace() {
	storageDir := GetStorageDir()
	if _, err := os.Stat(storageDir); os.IsNotExist(err) {
		return
	}

	// Real free-space probe on the directory's filesystem (statfs / Win32).
	const lowFreeThreshold = 100 * 1024 * 1024
	if free, ok := freeDiskBytes(storageDir); ok && free < lowFreeThreshold {
		slog.Warn("low disk free space on storage volume", "freeMB", float64(free)/(1024*1024))
	}

	var totalSize int64
	_ = filepath.Walk(storageDir, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() {
			totalSize += info.Size()
		}
		return nil
	})

	const maxRecommendedSize = 500 * 1024 * 1024
	if totalSize > maxRecommendedSize {
		slog.Warn("storage usage exceeds recommended threshold", "totalSizeMB", float64(totalSize)/(1024*1024))
	}
}
