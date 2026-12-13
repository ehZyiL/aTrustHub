package vpn

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
)

// LogEntry is one line of the app's log.
type LogEntry struct {
	At     time.Time
	Source string
	Line   string
	Route  *RouteEvent
}

// LogBus keeps the last lines the app and ZJU-Connect printed, for the
// window's log panel. It is safe from any goroutine.
type LogBus struct {
	mu     sync.Mutex
	limit  int
	lines  []LogEntry
	notify func()
	sink   io.Writer
	// sinkMu 串行化文件写，但不参与 b.mu：日志密集时不能让 UI 的 Tail()
	// 排在磁盘 IO 后面。
	sinkMu sync.Mutex
}

// NewLogBus returns a bus that keeps the last limit lines.
func NewLogBus(limit int) *LogBus {
	if limit <= 0 {
		limit = 500
	}
	return &LogBus{limit: limit}
}

// SetNotify sets what runs after a line is added, which redraws the
// window. It is called from the goroutine that logged.
func (b *LogBus) SetNotify(fn func()) {
	b.mu.Lock()
	b.notify = fn
	b.mu.Unlock()
}

// SetSink also writes every line to w, for a log file kept while the app
// runs. Pass nil to stop.
func (b *LogBus) SetSink(w io.Writer) {
	b.mu.Lock()
	b.sink = w
	b.mu.Unlock()
}

// Add appends one line per line of format.
func (b *LogBus) Add(source, format string) {
	at := time.Now()
	var pending []LogEntry
	b.mu.Lock()
	// 先读 sink：没有日志文件时不必为每行攒一份待写副本。
	// Add 是热路径，日志密集时这份无用分配会跟着放大。
	sink := b.sink
	for _, line := range strings.Split(strings.TrimRight(format, "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		entry := LogEntry{At: at, Source: source, Line: line}
		b.lines = append(b.lines, entry)
		if sink != nil {
			pending = append(pending, entry)
		}
	}
	if over := len(b.lines) - b.limit; over > 0 {
		// 原地前移，避免为每条日志分配一个新切片。
		n := copy(b.lines, b.lines[over:])
		// 尾部残留的 LogEntry 仍握着 Route 指针：不清零会让已淘汰的
		// RouteEvent 一直挂在底层数组上，GC 永远收不到。
		clear(b.lines[n:])
		b.lines = b.lines[:n]
	}
	notify := b.notify
	b.mu.Unlock()
	// 文件写放到锁外：日志最密的时候（连接重试、TLS 失败每秒几十条）
	// 正是界面最需要响应的时候，持锁做 IO 会把每帧的 Tail() 一起拖住。
	b.writeSink(sink, pending)
	if notify != nil {
		notify()
	}
}

// writeSink 在锁外串行写日志文件：既不占 b.mu，也不会让并发 Add 交错半行。
//
// 代价是放弃了一条旧保证：跨 goroutine 的两次 Add 之间，文件行序可能与
// 内存行序不一致（谁先抢到 sinkMu 谁先写），而旧实现持 b.mu 写，文件序
// 恒等于内存序。这里认为可以接受——内存序本身也只是「抢锁顺序」，不代表
// 真实因果；每行自带秒级时间戳，排障按时间读即可。单次 Add 内部的多行
// 仍然连续，因为整批在同一次 sinkMu 持有内写完。
func (b *LogBus) writeSink(sink io.Writer, entries []LogEntry) {
	if sink == nil || len(entries) == 0 {
		return
	}
	b.sinkMu.Lock()
	defer b.sinkMu.Unlock()
	for _, e := range entries {
		_, _ = fmt.Fprintf(sink, "%s [%s] %s\n", e.At.Format("2006-01-02 15:04:05"), e.Source, e.Line)
	}
}

// Upsert adds a line, or refreshes the time of an identical one already in the
// log and moves it to the end, so a repeated access shows once with its latest
// time instead of piling up.
func (b *LogBus) Upsert(source, line string) {
	b.upsert(source, line, nil)
}

func (b *LogBus) upsertRoute(source, line string, event RouteEvent) { b.upsert(source, line, &event) }

func (b *LogBus) upsert(source, line string, event *RouteEvent) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	at := time.Now()
	b.mu.Lock()
	replaced := false
	for i := range b.lines {
		if b.lines[i].Source == source && b.lines[i].Line == line {
			b.lines = append(b.lines[:i], b.lines[i+1:]...)
			replaced = true
			break
		}
	}
	entry := LogEntry{At: at, Source: source, Line: line, Route: event}
	if len(b.lines) < b.limit {
		b.lines = append(b.lines, entry)
	} else if len(b.lines) > 0 {
		// At capacity, evict the oldest entry without reallocating the panel buffer.
		copy(b.lines, b.lines[1:])
		b.lines[len(b.lines)-1] = entry
	}
	sink := b.sink
	notify := b.notify
	b.mu.Unlock()
	// Only a first sighting goes to the file; repeats just refresh the panel.
	// sink 为空时连这个单元素切片都不构造。
	if !replaced && sink != nil {
		b.writeSink(sink, []LogEntry{entry})
	}
	if notify != nil {
		notify()
	}
}

// Drop removes one line, if present, without touching the rest.
func (b *LogBus) Drop(source, line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	b.mu.Lock()
	for i := range b.lines {
		if b.lines[i].Source == source && b.lines[i].Line == line {
			// 与 Add 同理：原地前移后尾部会留一份重复引用，必须清零。
			n := copy(b.lines[i:], b.lines[i+1:])
			clear(b.lines[i+n:])
			b.lines = b.lines[:i+n]
			break
		}
	}
	notify := b.notify
	b.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// Tail returns the last n lines, oldest first.
func (b *LogBus) Tail(n int) []LogEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n <= 0 || n > len(b.lines) {
		n = len(b.lines)
	}
	out := make([]LogEntry, n)
	copy(out, b.lines[len(b.lines)-n:])
	for i := range out {
		if out[i].Route != nil {
			v := *out[i].Route
			out[i].Route = &v
		}
	}
	return out
}

// TailMatching returns up to limit of the newest lines matching keep, oldest
// first. The predicate runs under the bus lock and must not call back into the
// bus. Filtering happens before copying, so a caller that needs a handful of
// records does not pay a deep copy of every line on every frame.
func (b *LogBus) TailMatching(limit int, keep func(LogEntry) bool) []LogEntry {
	if limit <= 0 || keep == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	// Walk back from the newest line to find the window that holds the last
	// limit matches; start stays on the oldest of them.
	start, found := len(b.lines), 0
	for start > 0 && found < limit {
		start--
		if keep(b.lines[start]) {
			found++
		}
	}
	if found == 0 {
		return nil
	}
	out := make([]LogEntry, 0, found)
	for i := start; i < len(b.lines); i++ {
		if !keep(b.lines[i]) {
			continue
		}
		entry := b.lines[i]
		if entry.Route != nil {
			v := *entry.Route
			entry.Route = &v
		}
		out = append(out, entry)
	}
	return out
}

// Clear empties the log.
func (b *LogBus) Clear() {
	b.mu.Lock()
	b.lines = nil
	b.mu.Unlock()
}

// ClearAccess removes access records while retaining the operational log.
func (b *LogBus) ClearAccess() {
	b.ClearMatching(func(entry LogEntry) bool {
		return entry.Source == AccessOK || entry.Source == AccessFail
	})
}

// ClearMatching removes the selected in-memory records. The predicate runs
// under the bus lock and must not call back into the bus. File logs are retained.
func (b *LogBus) ClearMatching(matches func(LogEntry) bool) {
	b.mu.Lock()
	b.lines = slices.DeleteFunc(b.lines, matches)
	notify := b.notify
	b.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// Writer returns an io.Writer that adds what it receives to the bus under
// source. ZJU-Connect logs through the standard logger, so the app points
// that logger here.
func (b *LogBus) Writer(source string) io.Writer {
	return &busWriter{bus: b, source: source}
}

type busWriter struct {
	bus    *LogBus
	source string
	mu     sync.Mutex
	buf    bytes.Buffer
}

func (w *busWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, _ = w.buf.Write(p)
	for {
		line, err := w.buf.ReadString('\n')
		if err != nil {
			// Keep the partial line until its newline arrives.
			w.buf.Reset()
			_, _ = w.buf.WriteString(line)
			break
		}
		w.bus.Add(w.source, line)
	}
	return len(p), nil
}

// Flush adds what is left of a partial line, at shutdown.
func (w *busWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.buf.Len() > 0 {
		w.bus.Add(w.source, w.buf.String())
		w.buf.Reset()
	}
}
