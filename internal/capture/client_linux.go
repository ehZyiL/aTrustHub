package capture

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"
)

var ErrHelperUnavailable = errors.New("按软件接管助手未运行，请安装或启动 Linux 辅助服务")
var ErrHelperIncompatible = errors.New("辅助服务与当前应用版本不匹配，请更新辅助服务")

type controlClient struct {
	conn   *net.UnixConn
	reader *bufio.Reader
	token  string
	mu     sync.Mutex
	done   chan struct{}
	once   sync.Once
}

func dialControl(ctx context.Context, path string, expectedUID uint32) (*controlClient, error) {
	return dial(ctx, path, expectedUID, false)
}

// dialProbe 与 dialControl 的区别只有一点：不做 license_grant。探测只想知道
// 「现在能不能用」，不该替用户消耗一次许可签名，也不该让助手把一次探测当成
// 一次接管开始。
func dialProbe(ctx context.Context, path string, expectedUID uint32) (*controlClient, error) {
	return dial(ctx, path, expectedUID, true)
}

func dial(ctx context.Context, path string, expectedUID uint32, probe bool) (*controlClient, error) {
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrHelperUnavailable
	}
	conn := c.(*net.UnixConn)
	cred, err := peerCredentials(conn)
	if err != nil || cred.Uid != expectedUID {
		conn.Close()
		return nil, errors.New("capture: unexpected helper identity")
	}
	client := &controlClient{conn: conn, reader: bufio.NewReaderSize(conn, maxFrame), done: make(chan struct{})}
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var hello frame
	if err := readFrame(client.reader, &hello); err != nil {
		conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if hello.Version != ProtocolVersion || hello.Type != "hello" || len(hello.Token) != 64 {
		conn.Close()
		return nil, ErrHelperIncompatible
	}
	client.token = hello.Token
	// 判「组合对不对」看构建属性，判「能不能干活」看运行状态：前者决定要不要
	// 换掉其中一个，后者只决定现在等还是现在干。
	hasLicense := buildHasLicense()
	run := currentRun(ctx)
	switch {
	case hasLicense && hello.Challenge == nil:
		// 程序带许可，助手却不要求：本机装的是开发/未授权助手。
		conn.Close()
		return nil, fmt.Errorf("%w：本机安装的助手是未授权版本，而当前程序需要运行许可；"+
			"请在「Linux 软件接管助手」里更新辅助服务，或改用与本机助手匹配的程序", ErrHelperLicenseMismatch)
	case !hasLicense && hello.Challenge != nil:
		// 助手要求许可，程序却没有：本机装的是正式包助手，当前是开发构建。
		conn.Close()
		return nil, fmt.Errorf("%w：本机安装的助手来自正式包、要求运行许可，而当前程序不带许可（开发构建）；"+
			"请在「Linux 软件接管助手」里更新辅助服务，或改用正式发布包", ErrHelperLicenseMismatch)
	case hasLicense && run == nil:
		// 组合是对的，只是这次运行还没拿到许可。可等待，不是配置错误。
		conn.Close()
		return nil, fmt.Errorf("%w：本机安装的助手来自正式包、要求运行许可，而当前程序尚未取得运行许可；"+
			"请确认已登录授权且网络可用，许可生效后会自动重试", ErrLicenseNotActive)
	case probe:
		// 探测到此为止：兼容性已经确认，签名留给真正要接管的那一次。
	case run != nil:
		sequence, err := client.grantLicense(ctx, run, hello.Challenge, "start")
		if err != nil {
			conn.Close()
			return nil, err
		}
		go client.syncLicense(run, sequence)
	}
	return client, nil
}

func (c *controlClient) call(ctx context.Context, req frame) (frame, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var res frame
	if err := ctx.Err(); err != nil {
		return res, err
	}
	// Include rollback in the response budget: attach may spend 20 seconds
	// installing and another 15 seconds recovering its journal.
	budget := 30 * time.Second
	if req.Type == "attach" || req.Type == "system_start" || req.Type == "system_sync" {
		budget = 40 * time.Second
	}
	deadline := time.Now().Add(budget)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = c.conn.SetDeadline(deadline)
	// Cancelling a pending request invalidates the whole lease, rather than
	// leaving a late response to be mistaken for the next request.
	stop := context.AfterFunc(ctx, c.close)
	defer stop()
	req.Version, req.Token = ProtocolVersion, c.token
	if err := writeFrame(c.conn, req); err != nil {
		c.close()
		return res, err
	}
	if err := readFrame(c.reader, &res); err != nil {
		c.close()
		return res, err
	}
	if res.Version != ProtocolVersion || res.Type != req.Type {
		c.close()
		return res, errors.New("capture: invalid helper response")
	}
	if res.Error != "" {
		return res, errors.New(res.Error)
	}
	return res, nil
}

func (c *controlClient) close() {
	c.once.Do(func() {
		if c.done != nil {
			close(c.done)
		}
		_ = c.conn.Close()
	})
}

// HelperAvailable performs a bounded authenticated handshake without changing
// any system state. Installation is intentionally separate from app startup.
func HelperAvailable(ctx context.Context) error {
	c, err := dialProbe(ctx, SocketPath(os.Getuid()), 0)
	if err == nil {
		c.close()
	}
	return err
}
