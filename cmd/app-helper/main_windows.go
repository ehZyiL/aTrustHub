package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	relayfirewall "github.com/ehzyil/connect-hub/internal/relay/firewall"
	"github.com/ehzyil/connect-hub/internal/wincapture"
	"github.com/mythologyli/zju-connect/hublicense"
	"golang.org/x/sys/windows"
)

var desktopLicenseBuild string

func main() {
	pipe := flag.String("pipe", "", "desktop pipe session")
	watchdog := flag.String("watchdog", "", "network recovery session")
	protocolVersion := flag.Bool("protocol-version", false, "print the capture helper protocol version")
	authorizationRequired := flag.Bool("authorization-required", false, "report whether desktop licence trust is embedded")
	firewallOp := flag.String("firewall-op", "", "one-shot firewall operation file")
	firewallResult := flag.String("firewall-result", "", "where to write the firewall result")
	parent := flag.Uint("parent", 0, "expected parent process ID")
	created := flag.Uint64("created", 0, "expected parent creation time")
	flag.Parse()
	if len(os.Args) == 1 {
		explainManualLaunch()
		os.Exit(2)
	}
	if *protocolVersion {
		if flag.NArg() != 0 || *pipe != "" || *watchdog != "" || *parent != 0 || *created != 0 ||
			*firewallOp != "" || *firewallResult != "" || *authorizationRequired {
			os.Exit(2)
		}
		fmt.Println(wincapture.ProtocolVersion)
		return
	}
	if *authorizationRequired {
		if flag.NArg() != 0 || *pipe != "" || *watchdog != "" || *parent != 0 || *created != 0 ||
			*firewallOp != "" || *firewallResult != "" {
			os.Exit(2)
		}
		if err := reportAuthorizationRequired(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	// The firewall mode is a one-shot privileged operation: it verifies that the
	// process that launched it is the desktop, then performs exactly one create,
	// query or delete for this app's own rule name.
	if *firewallOp != "" || *firewallResult != "" {
		if *firewallOp == "" || *firewallResult == "" || *pipe != "" || *watchdog != "" ||
			*parent == 0 || *created == 0 || uint64(*parent) > 0xffffffff {
			os.Exit(2)
		}
		if err := relayfirewall.VerifyLaunchCaller(relayfirewall.ProcessIdentity{PID: uint32(*parent), Created: *created}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		trust, trustErr := embeddedTrust()
		if trustErr != nil && desktopLicenseBuild != "" {
			// 配置损坏与许可过期在助手侧都表现为 ErrLicense，至少留一行能区分。
			fmt.Fprintln(os.Stderr, "embedded license trust config:", trustErr)
		}
		if err := relayfirewall.FirewallHelperMain(*firewallOp, *firewallResult, trust, desktopLicenseBuild != ""); err != nil {
			fmt.Fprintln(os.Stderr, "firewall helper stopped")
			os.Exit(1)
		}
		return
	}
	if flag.NArg() != 0 || (*pipe == "") == (*watchdog == "") || uint64(*parent) > 0xffffffff {
		os.Exit(2)
	}
	identity := wincapture.Identity{PID: uint32(*parent), Created: *created}
	var err error
	if *watchdog != "" {
		err = wincapture.RunWatchdog(context.Background(), *watchdog, identity)
	} else {
		var trust *hublicense.Trust
		trust, err = embeddedTrust()
		if err == nil {
			err = wincapture.RunLicensedHelper(context.Background(), *pipe, identity, trust)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Windows capture helper stopped")
		os.Exit(1)
	}
}

// explainManualLaunch answers a user who double-clicked the helper in core/.
// Without it the elevated-only helper exits silently with no window at all.
func explainManualLaunch() {
	text, _ := windows.UTF16PtrFromString("此程序由 EasyConnect Hub 自动启动，请勿手动运行。\n\n请回到程序目录双击 easyconnect-hub.exe。")
	caption, _ := windows.UTF16PtrFromString("EasyConnect Hub")
	_, _ = windows.MessageBox(0, text, caption, windows.MB_OK|windows.MB_ICONINFORMATION|windows.MB_SETFOREGROUND)
}
