//go:build windows

package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/ehzyil/connect-hub/internal/cleanup/taskio"
	"github.com/ehzyil/connect-hub/internal/components"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const recoveryReceiptKey = `SOFTWARE\ConnectHub-Cleanup\Recovery`

func newRecoveryStaging() (string, func(), error) {
	if !IsElevated() {
		return "", nil, errors.New("备份与恢复需要管理员授权")
	}
	parent, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return "", nil, err
	}
	id, err := components.NewID()
	if err != nil {
		return "", nil, err
	}
	path := filepath.Join(parent, "ConnectHub-Cleanup-"+id)
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", nil, err
	}
	// The owner and inheritable ACL keep the staged bytes writable only by
	// administrators and SYSTEM, including during validation and restoration.
	sd, err := windows.SecurityDescriptorFromString("O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return "", nil, err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	if err := windows.CreateDirectory(name, &sa); err != nil {
		return "", nil, err
	}
	return path, func() { _ = os.RemoveAll(path) }, nil
}

func recoveryReceiptName(backupDir string) (string, error) {
	userSID, err := taskio.CurrentUserSID()
	if err != nil {
		return "", err
	}
	absolute, err := filepath.Abs(backupDir)
	if err != nil {
		return "", err
	}
	name := sha256.Sum256([]byte(userSID + "\x00" + strings.ToLower(filepath.Clean(absolute))))
	return hex.EncodeToString(name[:]), nil
}

func publishRecoveryBackup(ctx context.Context, source, destination string) error {
	digest, err := recoveryPayloadDigest(source)
	if err != nil {
		return err
	}
	name, err := recoveryReceiptName(destination)
	if err != nil {
		return err
	}
	// 发布失败时要回收半成品，但绝不能删掉一个已存在的备份（例如备份 ID 撞车）。
	// 这里只是保护已有数据，真正的写入仍然走下面 pin 过的目录句柄。
	exists := true
	if _, err := os.Stat(destination); err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		exists = false
	}
	discard := func() {
		if !exists {
			discardRecoveryBackup(destination)
		}
	}
	// The digest is taken from the protected copy before any bytes are published.
	if err := copyRecoveryFiles(ctx, source, destination); err != nil {
		discard()
		return err
	}
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, recoveryReceiptKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		discard()
		return err
	}
	defer key.Close()
	if err := key.SetBinaryValue(name, digest); err != nil {
		discard()
		return err
	}
	return nil
}

// discardRecoveryBackup 回收发布失败留下的半成品。没有回执的备份既不能走可信
// 恢复，也不该无限堆积，所以失败时连同已复制的字节一起删掉；删除同样经过
// pin 过的父目录句柄，避免把中途被换成重解析点的目录当成要删的树。
func discardRecoveryBackup(destination string) {
	parent, err := openRecoveryDirectory(filepath.Dir(destination), false)
	if err != nil {
		return
	}
	defer parent.Close()
	_ = parent.RemoveAll(filepath.Base(destination))
}

func copyRecoveryFiles(ctx context.Context, source, destination string) error {
	root, err := openRecoveryDirectory(source, false)
	if err != nil {
		return err
	}
	defer root.Close()
	parent, err := openRecoveryDirectory(filepath.Dir(destination), true)
	if err != nil {
		return err
	}
	defer parent.Close()
	name := filepath.Base(destination)
	if err := parent.Mkdir(name, 0700); err != nil {
		return err
	}
	target, err := openRecoveryChild(parent, name, false)
	if err != nil {
		return err
	}
	defer target.Close()
	return fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == "." {
			return nil
		}
		if entry.IsDir() {
			return target.Mkdir(path, 0700)
		}
		if !entry.Type().IsRegular() {
			return errors.New("恢复备份必须只包含普通文件和目录")
		}
		input, err := root.Open(path)
		if err != nil {
			return err
		}
		defer input.Close()
		info, err := input.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("恢复备份必须只包含普通文件和目录")
		}
		output, err := target.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(output, input)
		return errors.Join(copyErr, output.Close())
	})
}

func RestoreTrustedBackup(ctx context.Context, manifestPath string, report *ReportWriter) error {
	if !IsElevated() || filepath.Base(manifestPath) != "manifest.json" || !components.ValidID(filepath.Base(filepath.Dir(manifestPath))) {
		return errors.New("无效的本机恢复路径或管理员权限不足")
	}
	backupDir := filepath.Dir(manifestPath)
	name, err := recoveryReceiptName(backupDir)
	if err != nil {
		return err
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, recoveryReceiptKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return errors.New("找不到由本机清理组件保存的恢复记录")
	}
	defer key.Close()
	want, _, err := key.GetBinaryValue(name)
	if err != nil || len(want) != sha256.Size {
		return errors.New("找不到由本机清理组件保存的恢复记录")
	}
	stage, remove, err := newRecoveryStaging()
	if err != nil {
		return err
	}
	defer remove()
	stagedBackup := filepath.Join(stage, filepath.Base(backupDir))
	if err := copyRecoveryFiles(ctx, backupDir, stagedBackup); err != nil {
		return err
	}
	digest, err := recoveryPayloadDigest(stagedBackup)
	if err != nil || subtle.ConstantTimeCompare(want, digest) != 1 {
		return errors.New("备份内容与本机恢复记录不符")
	}
	return RestoreBackupContext(ctx, filepath.Join(stagedBackup, "manifest.json"), report)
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
