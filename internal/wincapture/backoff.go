package wincapture

import "time"

// stopRetryBackoff 让停止重试从 250ms 退到最多 2s：助手退出、网卡移除、DNS 回执
// 清理都需要时间，立刻重试只会得到同一个失败。
func stopRetryBackoff(attempts int) time.Duration {
	backoff := 250 * time.Millisecond
	for i := 1; i < attempts && backoff < 2*time.Second; i++ {
		backoff *= 2
	}
	if backoff > 2*time.Second {
		backoff = 2 * time.Second
	}
	return backoff
}
