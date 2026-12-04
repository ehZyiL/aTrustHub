//go:build windows

package service

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ehzyil/connect-hub/internal/cleanup/taskio"
)

const recoverySealFile = "recovery.seal"

type recoverySeal struct {
	Version    int    `json:"version"`
	UserSID    string `json:"userSid"`
	BackupDir  string `json:"backupDir"`
	BackupID   string `json:"backupId"`
	PayloadSHA string `json:"payloadSha256"`
}

func writeRecoverySeal(backupDir string) error {
	userSID, err := taskio.CurrentUserSID()
	if err != nil {
		return err
	}
	absolute, err := filepath.Abs(backupDir)
	if err != nil {
		return err
	}
	var manifest BackupManifest
	if err := readManifest(filepath.Join(backupDir, "manifest.json"), &manifest); err != nil || manifest.BackupID != filepath.Base(backupDir) {
		return errors.New("恢复备份标识不匹配")
	}
	digest, err := recoveryPayloadDigest(backupDir)
	if err != nil {
		return err
	}
	record, err := json.Marshal(recoverySeal{Version: 1, UserSID: userSID, BackupDir: filepath.Clean(absolute), BackupID: manifest.BackupID, PayloadSHA: hex.EncodeToString(digest)})
	if err != nil {
		return err
	}
	sealed, err := taskio.ProtectCurrentUser(record)
	if err != nil {
		return err
	}
	return taskio.WriteBytes(backupDir, recoverySealFile, sealed)
}

func TrustedRecovery(manifestPath string) bool {
	if filepath.Base(manifestPath) != "manifest.json" {
		return false
	}
	backupDir := filepath.Dir(manifestPath)
	sealPath := filepath.Join(backupDir, recoverySealFile)
	sealInfo, err := os.Lstat(sealPath)
	if err != nil || !sealInfo.Mode().IsRegular() || sealInfo.Size() <= 0 || sealInfo.Size() > 64<<10 {
		return false
	}
	sealed, err := os.ReadFile(sealPath)
	if err != nil {
		return false
	}
	plain, err := taskio.UnprotectCurrentUser(sealed)
	if err != nil {
		return false
	}
	var record recoverySeal
	if json.Unmarshal(plain, &record) != nil || record.Version != 1 {
		return false
	}
	userSID, err := taskio.CurrentUserSID()
	if err != nil || record.UserSID != userSID {
		return false
	}
	absolute, err := filepath.Abs(backupDir)
	if err != nil || filepath.Clean(absolute) != record.BackupDir {
		return false
	}
	digest, err := recoveryPayloadDigest(backupDir)
	if err != nil {
		return false
	}
	storedDigest, err := hex.DecodeString(record.PayloadSHA)
	if err != nil || len(storedDigest) != sha256.Size || subtle.ConstantTimeCompare(storedDigest, digest) != 1 {
		return false
	}
	var parsed BackupManifest
	if readManifest(manifestPath, &parsed) != nil || parsed.BackupID != record.BackupID || parsed.BackupID != filepath.Base(backupDir) || validateRestore(backupDir, &parsed) != nil {
		return false
	}
	return true
}

func recoveryPayloadDigest(root string) ([]byte, error) {
	h := sha256.New()
	files := 0
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return errors.New("恢复备份不能包含链接")
		}
		if entry.IsDir() {
			return nil
		}
		if filepath.Clean(path) == filepath.Join(filepath.Clean(root), recoverySealFile) {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("恢复备份包含非普通文件")
		}
		files++
		if files > 100000 {
			return errors.New("恢复备份文件数量超限")
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		fmt.Fprintf(h, "%d:%s:%d:", len(relative), relative, info.Size())
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(h, file)
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		_, _ = io.WriteString(h, "\x00")
		return nil
	})
	if err != nil {
		return nil, err
	}
	if files == 0 || strings.TrimSpace(root) == "" {
		return nil, errors.New("恢复备份为空")
	}
	return h.Sum(nil), nil
}
