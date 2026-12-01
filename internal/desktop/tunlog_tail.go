package desktop

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const tunLogReadLimit = 256 * 1024
const tunLogLineLimit = 64 * 1024

// logFileTail follows complete lines only. The descriptor is short-lived so
// helper restarts may replace files on Windows too. Each poll has bounded work.
type logFileTail struct {
	info       os.FileInfo
	offset     int64
	discard    bool
	startAtEnd bool
	anchor     []byte
}

func (t *logFileTail) poll(path string, emit func(string)) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		t.info, t.offset, t.discard, t.startAtEnd, t.anchor = nil, 0, false, false, nil
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if t.startAtEnd {
		t.info, t.offset, t.startAtEnd = info, info.Size(), false
		t.rememberAnchor(f)
		// Do not publish the suffix of a line that began before this run.
		t.discard = len(t.anchor) > 0 && t.anchor[len(t.anchor)-1] != '\n'
		return nil
	}
	var unchanged bool
	if len(t.anchor) > 0 {
		previous := make([]byte, len(t.anchor))
		_, readErr := f.ReadAt(previous, t.offset-int64(len(previous)))
		unchanged = readErr == nil && bytes.Equal(previous, t.anchor)
	} else {
		unchanged = true
	}
	if t.info != nil && (!os.SameFile(t.info, info) || info.Size() < t.info.Size() || !unchanged) {
		t.offset, t.discard = 0, false
	}
	t.info = info
	defer t.rememberAnchor(f)
	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return err
	}
	r := bufio.NewReaderSize(io.LimitReader(f, tunLogReadLimit), tunLogLineLimit)
	for {
		line, err := r.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			// Skip an oversized line without retaining an unbounded fragment.
			t.offset += int64(len(line))
			t.discard = true
			continue
		}
		if err != nil {
			if err == io.EOF {
				return nil // Leave an incomplete line for the next poll.
			}
			return err
		}
		t.offset += int64(len(line))
		if !t.discard {
			emit(strings.TrimRight(string(line), "\r\n"))
		}
		t.discard = false
	}
}

// Check the bytes immediately before the cursor on the next poll as well as
// file identity/size: truncation can regrow beyond the previous size in a second.
func (t *logFileTail) rememberAnchor(f *os.File) {
	t.anchor = make([]byte, min(t.offset, 32))
	if _, err := f.ReadAt(t.anchor, t.offset-int64(len(t.anchor))); err != nil {
		t.anchor = nil
	}
}

// startTUNLogTail bridges legacy helper diagnostics and accesses into the same bus
// as current application capture. Existing files are skipped at app startup:
// the window is a current-run cache, not an archive of earlier sessions.
func (a *app) startTUNLogTail(stop <-chan struct{}) <-chan struct{} {
	tails := []struct {
		name string
		tail logFileTail
		err  string
		emit func(string)
	}{
		{name: "tun.log", tail: logFileTail{startAtEnd: true}, emit: func(line string) { a.bus.Add(logTUNSource, line) }},
		{name: "tun-launch.log", tail: logFileTail{startAtEnd: true}, emit: func(line string) { a.bus.Add(logTUNSource, line) }},
		{name: "tun-access.log", tail: logFileTail{startAtEnd: true}, emit: func(line string) {
			var rec accessRecord
			if json.Unmarshal([]byte(line), &rec) == nil {
				a.publishAccess(rec)
			}
		}},
	}
	poll := func() {
		for i := range tails {
			item := &tails[i]
			errText := ""
			if err := item.tail.poll(filepath.Join(a.dir, item.name), item.emit); err != nil {
				errText = err.Error()
			}
			if errText != "" && errText != item.err {
				a.tunLogf("读取 %s 失败：%s", item.name, errText)
			}
			item.err = errText
		}
	}
	poll()
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				poll()
			}
		}
	}()
	return done
}
