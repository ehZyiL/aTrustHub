package vpn

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/ehzyil/connect-hub/internal/workeripc"
)

// CheckWorker requires a build-receipt digest and an absolute path. It sends no
// gateway address or credentials, verifies the v7 probe, and reaps the process.
func CheckWorker(ctx context.Context, options WorkerOptions, expectedSHA256 string) error {
	if !filepath.IsAbs(options.Path) {
		return errors.New("Worker preflight requires an absolute path")
	}
	expected, err := hex.DecodeString(expectedSHA256)
	if err != nil || len(expected) != sha256.Size {
		return errors.New("Worker receipt digest is invalid")
	}
	file, err := os.Open(options.Path)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 128<<20 {
		_ = file.Close()
		return errors.New("Worker executable size or type is invalid")
	}
	hash := sha256.New()
	_, err = io.Copy(hash, io.LimitReader(file, (128<<20)+1))
	_ = file.Close()
	if err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != hex.EncodeToString(expected) {
		return errors.New("Worker executable does not match build receipt")
	}
	bin, args, err := workerCommand(options)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = time.Second
	hideWorkerCmd(cmd)
	cmd.Stderr = io.Discard
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return err
	}
	defer func() { _ = cmd.Process.Kill(); _ = stdin.Close(); _ = stdout.Close() }()
	probeID := "preflight"
	if err := json.NewEncoder(stdin).Encode(workeripc.Message{Version: workeripc.Version, Session: probeID, Type: "capabilities_probe"}); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	_ = stdin.Close()
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4096), workeripc.MaxMessage)
	var reply workeripc.Message
	valid := scanner.Scan() && json.Unmarshal(scanner.Bytes(), &reply) == nil && reply.Version == workeripc.Version && reply.Session == probeID && reply.Type == "capabilities"
	if !valid {
		_ = cmd.Process.Kill()
	}
	if err := cmd.Wait(); err != nil || !valid {
		return errors.New("Worker protocol preflight failed")
	}
	for _, capability := range reply.Capabilities {
		if capability == "worker_v7" {
			return nil
		}
	}
	return errors.New("Worker lacks required protocol capability")
}
