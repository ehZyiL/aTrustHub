package vpn

import (
	"context"
	"errors"
	"runtime"

	"github.com/ehzyil/connect-hub/internal/model"
	"github.com/ehzyil/connect-hub/internal/vpn/contract"
	"github.com/mythologyli/zju-connect/underlay"
)

type Underlay = contract.Underlay
type UnderlayFactory = contract.UnderlayFactory

func desktopUnderlayFactory(dns string) UnderlayFactory {
	return func(ctx context.Context, _ model.AccessPoint) (Underlay, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if runtime.GOOS == "android" {
			return nil, errors.New("Android 必须显式提供已确认的物理网络拨号工厂")
		}
		return underlay.New(underlay.Options{AutoDetect: true, LocalDNSServer: dns})
	}
}
