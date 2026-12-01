package desktop

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ehzyil/connect-hub/internal/vpn"
)

func appendLogFixture(t *testing.T, path, value string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(value)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("append: %v; close: %v", err, closeErr)
	}
}

func TestLogFileTailPartialReplacementAndTruncation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tun.log")
	var tail logFileTail
	var got []string
	poll := func(want []string) {
		t.Helper()
		if err := tail.poll(path, func(s string) { got = append(got, s) }); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %q; want %q", got, want)
		}
	}
	appendLogFixture(t, path, "first\npar")
	poll([]string{"first"})
	poll([]string{"first"})
	appendLogFixture(t, path, "tial\r\n")
	poll([]string{"first", "partial"})
	// A helper may truncate and grow past the old offset between two polls.
	if err := os.WriteFile(path, []byte("replacement-with-a-longer-line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	poll([]string{"first", "partial", "replacement-with-a-longer-line"})
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	appendLogFixture(t, path, "new-file\n")
	poll([]string{"first", "partial", "replacement-with-a-longer-line", "new-file"})
	if err := os.WriteFile(path, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	poll([]string{"first", "partial", "replacement-with-a-longer-line", "new-file", "x"})
}

func TestLogFileTailBoundsAndMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tun.log")
	tail := logFileTail{startAtEnd: true}
	var got []string
	poll := func() {
		t.Helper()
		if err := tail.poll(path, func(s string) { got = append(got, s) }); err != nil {
			t.Fatal(err)
		}
	}
	poll() // A missing file at startup must not hide its first later records.
	appendLogFixture(t, path, strings.Repeat("x", tunLogReadLimit+100)+"\nkept\n")
	poll()
	if tail.offset > tunLogReadLimit || len(got) != 0 {
		t.Fatalf("unbounded or partial read: offset=%d, lines=%q", tail.offset, got)
	}
	poll()
	if !reflect.DeepEqual(got, []string{"kept"}) {
		t.Fatalf("oversized fragment must not become a log entry: %q", got)
	}
}

func TestLogFileTailStartupSkipsExistingPartialLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tun.log")
	appendLogFixture(t, path, "old-complete\nold-par")
	tail := logFileTail{startAtEnd: true}
	var got []string
	emit := func(s string) { got = append(got, s) }
	if err := tail.poll(path, emit); err != nil {
		t.Fatal(err)
	}
	appendLogFixture(t, path, "tial\nnew-record\n")
	if err := tail.poll(path, emit); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"new-record"}) {
		t.Fatalf("startup produced a fabricated partial record: %q", got)
	}
}

func TestTUNLogTailBridgesCurrentRunAndStops(t *testing.T) {
	a := testApp(t)
	path := filepath.Join(a.dir, "tun.log")
	appendLogFixture(t, path, "previous-run\n")
	stop := make(chan struct{})
	done := a.startTUNLogTail(stop)
	t.Cleanup(func() {
		close(stop)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("tailer did not stop")
		}
	})
	appendLogFixture(t, path, "helper-ready\n")
	appendLogFixture(t, a.accessLogPath(), `{"t":123,"point":"demo","target":"service.test","port":443,"ok":false}`+"\n")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		entries := a.bus.Tail(0)
		if len(entries) >= 2 {
			if len(entries) != 2 || entries[0].Source != logTUNSource || entries[0].Line != "helper-ready" || entries[1].Source != vpn.AccessFail {
				t.Fatalf("incorrect bridge entries: %+v", entries)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("helper files were not published in the unified bus")
}
