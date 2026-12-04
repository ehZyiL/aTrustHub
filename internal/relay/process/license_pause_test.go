package process

import (
	"testing"

	"github.com/ehzyil/connect-hub/internal/license"
)

// 对端要证明新的分享会话时，签名失败有两种含义：还能干活的暂停（degraded /
// revoking），以及彻底结束（locked）。前两种要把 LicensePaused 回给边车，让它
// 先拒绝新会话；最后一种会直接关闭边车，不该再回暂停。
func TestLicenseSignPausedCoversPauseWindowOnly(t *testing.T) {
	for _, state := range []license.DesktopRunState{license.DesktopRunDegraded, license.DesktopRunRevoking} {
		if !licenseSignPaused(state) {
			t.Errorf("%s 应当回 LicensePaused", state)
		}
	}
	for _, state := range []license.DesktopRunState{license.DesktopRunActive, license.DesktopRunLocked} {
		if licenseSignPaused(state) {
			t.Errorf("%s 不该回 LicensePaused", state)
		}
	}
}
