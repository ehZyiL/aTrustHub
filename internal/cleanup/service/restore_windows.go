//go:build windows

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/ehzyil/connect-hub/internal/components"
	"golang.org/x/sys/windows"
)

// RestoreBackup 从指定的 manifest.json 执行一键还原
func RestoreBackup(manifestPath string, rw *ReportWriter) error {
	return RestoreBackupContext(context.Background(), manifestPath, rw)
}

func RestoreBackupContext(ctx context.Context, manifestPath string, rw *ReportWriter) error {
	var manifest BackupManifest
	if err := readManifest(manifestPath, &manifest); err != nil {
		return err
	}
	backupDir := filepath.Dir(manifestPath)
	// 备份目录名就是 BackupID。这条不变量在旧的可信恢复校验里存在，重构时丢了，
	// 现在补回：即使有回执绑定整包摘要，也不应该允许清单自称的 ID 与目录不符。
	if manifest.BackupID == "" || manifest.BackupID != filepath.Base(backupDir) {
		return errors.New("备份标识与所在目录不一致")
	}
	if err := validateRestore(backupDir, &manifest); err != nil {
		return err
	}

	if rw != nil {
		_ = rw.WriteEvent(ReportEvent{
			Event:    "start",
			BackupID: manifest.BackupID,
			Total:    len(manifest.Registry) + len(manifest.Files) + len(manifest.Certificates) + len(manifest.Policies),
		})
	}

	okCount := 0
	failedCount := 0

	// 1. 还原注册表
	for _, regItem := range manifest.Registry {
		if err := checkpoint(ctx, rw, "reg:"+regItem.Key); err != nil {
			return err
		}
		fullRegPath := filepath.Join(backupDir, regItem.BackupFile)
		args := []string{"import", fullRegPath}
		if regItem.View == "32" || regItem.View == "64" {
			args = append(args, "/reg:"+regItem.View)
		}
		cmd := exec.Command("reg.exe", args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd.Run(); err != nil {
			failedCount++
			if rw != nil {
				_ = rw.WriteEvent(ReportEvent{
					Event:   "item",
					ID:      "reg:" + regItem.Key,
					Status:  StatusFailed,
					Message: fmt.Sprintf("还原注册表失败: %v", err),
				})
			}
		} else {
			okCount++
			if rw != nil {
				_ = rw.WriteEvent(ReportEvent{
					Event:   "item",
					ID:      "reg:" + regItem.Key,
					Status:  StatusOk,
					Message: "已还原注册表项",
				})
			}
		}
	}

	// 2. 还原文件
	for _, fileItem := range manifest.Files {
		if err := checkpoint(ctx, rw, "file:"+fileItem.OriginalPath); err != nil {
			return err
		}
		fullBackupPath := filepath.Join(backupDir, fileItem.BackupPath)
		if err := restoreSingleFile(fullBackupPath, fileItem.OriginalPath); err != nil {
			failedCount++
			if rw != nil {
				_ = rw.WriteEvent(ReportEvent{
					Event:   "item",
					ID:      "file:" + fileItem.OriginalPath,
					Status:  StatusFailed,
					Message: fmt.Sprintf("还原文件失败: %v", err),
				})
			}
		} else {
			okCount++
			if rw != nil {
				_ = rw.WriteEvent(ReportEvent{
					Event:   "item",
					ID:      "file:" + fileItem.OriginalPath,
					Status:  StatusOk,
					Message: "已还原文件",
				})
			}
		}
	}

	// 3. 还原证书
	for _, certItem := range manifest.Certificates {
		if err := checkpoint(ctx, rw, "cert:"+certItem.Thumbprint); err != nil {
			return err
		}
		fullCertPath := filepath.Join(backupDir, certItem.BackupFile)
		args := []string{"-addstore", "-f", certItem.Store, fullCertPath}
		if certItem.LocalMachine != nil && !*certItem.LocalMachine {
			args = append([]string{"-user"}, args...)
		}
		cmd := exec.Command("certutil.exe", args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd.Run(); err != nil {
			failedCount++
			if rw != nil {
				_ = rw.WriteEvent(ReportEvent{
					Event:   "item",
					ID:      "cert:" + certItem.Thumbprint,
					Status:  StatusFailed,
					Message: fmt.Sprintf("还原证书失败: %v", err),
				})
			}
		} else {
			okCount++
			if rw != nil {
				_ = rw.WriteEvent(ReportEvent{
					Event:   "item",
					ID:      "cert:" + certItem.Thumbprint,
					Status:  StatusOk,
					Message: "已还原根证书",
				})
			}
		}
	}

	for _, policy := range manifest.Policies {
		id := "policy:" + policy.Key + `\` + policy.Value
		if err := checkpoint(ctx, rw, id); err != nil {
			return err
		}
		status, message := StatusOk, "已还原策略值"
		if err := restorePolicyValue(policy); err != nil {
			failedCount++
			status, message = StatusFailed, fmt.Sprintf("还原策略值失败: %v", err)
		} else {
			okCount++
		}
		if rw != nil {
			_ = rw.WriteEvent(ReportEvent{Event: "item", ID: id, Status: status, Message: message})
		}
	}

	exitCode := 0
	if failedCount > 0 {
		exitCode = 1
	}

	if rw != nil {
		_ = rw.WriteEvent(ReportEvent{
			Event:  "end",
			Ok:     okCount,
			Failed: failedCount,
			Exit:   exitCode,
		})
	}

	if failedCount > 0 {
		return fmt.Errorf("还原过程中有 %d 项失败", failedCount)
	}

	return rw.Err()
}

func restoreSingleFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	parent, err := openRecoveryDirectory(filepath.Dir(dst), true)
	if err != nil {
		return err
	}
	defer parent.Close()

	id, err := components.NewID()
	if err != nil {
		return err
	}
	temp := ".connect-hub-restore-" + id
	out, err := parent.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer parent.Remove(temp)

	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return parent.Rename(temp, filepath.Base(dst))
}

// Open each directory relative to a pinned parent. Comparing the opened
// directory with Lstat also detects redirection between the check and open.
//
// 路径中任何一级目录是重解析点（junction / 符号链接 / 卷挂载点）都直接拒绝。
// 这里不能「先解析再写」：恢复的目标路径来自备份清单，但目录本身在提权进程
// 之外可被普通用户替换——把 C:\Users\x\Documents 换成指向 System32 的
// junction，就能让提权恢复往受保护目录写文件。清理只还原深信服组件与网络驱动
// 这类机器级路径，正常不会经过用户级挂载点，所以这里选择 fail closed。
func openRecoveryDirectory(path string, create bool) (*os.Root, error) {
	path = filepath.Clean(path)
	volume := filepath.VolumeName(path)
	if !filepath.IsAbs(path) || len(volume) != 2 || volume[1] != ':' {
		return nil, errors.New("恢复路径必须位于本地盘符（不支持 UNC 或相对路径）")
	}
	root, err := os.OpenRoot(volume + `\`)
	if err != nil {
		return nil, err
	}
	prefix := volume + `\`
	for name := range strings.SplitSeq(strings.TrimPrefix(path[len(volume):], `\`), `\`) {
		if name == "" {
			continue
		}
		prefix = filepath.Join(prefix, name)
		next, err := openRecoveryChild(root, name, create)
		_ = root.Close()
		if err != nil {
			return nil, fmt.Errorf("恢复路径 %s 不可用：%w", prefix, err)
		}
		root = next
	}
	return root, nil
}

func openRecoveryChild(parent *os.Root, name string, create bool) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if create && os.IsNotExist(err) {
		if err := parent.Mkdir(name, 0755); err != nil && !os.IsExist(err) {
			return nil, err
		}
		info, err = parent.Lstat(name)
	}
	if err != nil {
		return nil, err
	}
	attrs, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok || !info.IsDir() || attrs.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return nil, errors.New("恢复路径不能经过重解析点（junction / 符号链接 / 卷挂载点），请先手动核对目标目录")
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = root.Close()
		return nil, errors.New("恢复目录在操作期间发生变化")
	}
	return root, nil
}

// ListBackups 列出指定根目录下所有可用的备份点
func ListBackups(backupRootDir string) ([]BackupManifest, error) {
	if backupRootDir == "" {
		backupRootDir = DefaultBackupRootDir()
	}

	entries, err := os.ReadDir(backupRootDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var result []BackupManifest
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		mPath := filepath.Join(backupRootDir, e.Name(), "manifest.json")
		data, err := os.ReadFile(mPath)
		if err != nil {
			continue
		}
		var m BackupManifest
		if err := json.Unmarshal(data, &m); err == nil {
			result = append(result, m)
		}
	}
	return result, nil
}
