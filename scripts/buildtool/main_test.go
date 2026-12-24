package main

import (
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ehzyil/connect-hub/internal/license"
)

// The same input must resolve identically regardless of the caller's directory.
func TestBuildContextIgnoresAmbientWorkspaceAndTarget(t *testing.T) {
	t.Setenv("GOWORK", filepath.Join(t.TempDir(), "wrong.work"))
	t.Setenv("GOFLAGS", "-mod=mod -tags=unexpected")
	t.Setenv("GOOS", "plan9")
	t.Setenv("GOTOOLCHAIN", "auto")
	env := buildEnv(map[string]string{"GOOS": "linux", "GOARCH": "arm64"})
	seen := map[string]string{}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		if runtime.GOOS == "windows" {
			key = strings.ToUpper(key)
		}
		if _, exists := seen[key]; exists {
			t.Fatalf("duplicate environment key %q", key)
		}
		seen[key] = value
	}
	for key, want := range map[string]string{"GOWORK": "off", "GOFLAGS": "-mod=readonly", "GOOS": "linux", "GOARCH": "arm64", "GOTOOLCHAIN": "local", "CGO_ENABLED": "0"} {
		if seen[key] != want {
			t.Fatalf("%s=%q, want %q", key, seen[key], want)
		}
	}
}

func TestWrongKernelAndUTLSAreRejected(t *testing.T) {
	root := t.TempDir()
	worker := filepath.Join(root, "third_party", "zju-connect")
	kernel := module{Path: "github.com/mythologyli/zju-connect", Replace: &module{Dir: filepath.Join(root, "third_party/zju-connect")}}
	upstream := module{Path: "github.com/refraction-networking/utls", Version: "v1.8.2"}
	patched := module{Path: upstream.Path, Replace: &module{Dir: filepath.Join(worker, "third_party/utls")}}
	main := module{Path: kernel.Path, Dir: worker}
	encode := func(ms ...module) []byte {
		var data []byte
		for _, m := range ms {
			b, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			data = append(data, b...)
			data = append(data, '\n')
		}
		return data
	}
	for _, tc := range []struct {
		name      string
		hub, work []byte
		valid     bool
	}{
		{"unified kernel and TLS", encode(kernel, patched), encode(main, patched), true},
		{"Hub uses upstream TLS", encode(kernel, upstream), encode(main, patched), false},
		{"Worker loses TLS patch", encode(kernel, patched), encode(main, upstream), false},
		{"Hub links external kernel", encode(module{Path: kernel.Path, Replace: &module{Dir: t.TempDir()}}, patched), encode(main, patched), false},
		{"Worker links external kernel", encode(kernel, patched), encode(module{Path: kernel.Path, Dir: t.TempDir()}, patched), false},
		{"incomplete module list", encode(kernel), encode(main, patched), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateModules(tc.hub, tc.work, root, worker)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
		})
	}
}

func TestSourceIncludesUntrackedCodeButExcludesExplicitLocalWorkspace(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"-c", "user.name=Build Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "--quiet", "-m", "fixture"},
	} {
		if _, err := output(root, nil, "git", args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.work", "go.work.sum", "unexpected.go"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hub, err := inspectSource(root, true)
	if err != nil {
		t.Fatal(err)
	}
	if !objectID(hub.Commit) || len(hub.Dirty) != 1 || hub.Dirty[0] != "?? unexpected.go" {
		t.Fatalf("unexpected Hub status: %+v", hub)
	}
	worker, err := inspectSource(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(worker.Dirty) != 3 {
		t.Fatalf("Worker ignored an input: %+v", worker)
	}
}

func TestKernelGateRejectsMissingOrMismatchedSubmodule(t *testing.T) {
	root := t.TempDir()
	kernel := filepath.Join(root, "third_party", "zju-connect")
	lock := inputs{KernelCommit: strings.Repeat("a", 40), KernelRepository: "example/kernel"}
	if err := validateKernelCheckout(root, kernel, lock); err == nil || !strings.Contains(err.Error(), "not initialized") {
		t.Fatalf("missing submodule: %v", err)
	}
	if err := os.MkdirAll(kernel, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kernel, ".git"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"update-index", "--add", "--cacheinfo", "160000," + lock.KernelCommit + ",third_party/zju-connect"},
		{"config", "-f", ".gitmodules", "submodule.third_party/zju-connect.url", "https://github.com/" + lock.KernelRepository + ".git"},
	} {
		if _, err := output(root, nil, "git", args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := validateKernelCheckout(root, kernel, lock); err != nil {
		t.Fatal(err)
	}
	wrong := lock
	wrong.KernelCommit = strings.Repeat("b", 40)
	if err := validateKernelCheckout(root, kernel, wrong); err == nil {
		t.Fatal("accepted mismatched gitlink")
	}
	wrong = lock
	wrong.KernelRepository = "example/other"
	if err := validateKernelCheckout(root, kernel, wrong); err == nil {
		t.Fatal("accepted mismatched repository")
	}
}

func TestExternalWorkerOverrideRejectedBeforeBuild(t *testing.T) {
	err := run(options{root: t.TempDir(), worker: t.TempDir(), action: "check", targetOS: "windows", arch: "amd64", development: true})
	if err == nil || !strings.Contains(err.Error(), "external -worker") {
		t.Fatalf("override error: %v", err)
	}
}

func TestAndroidLockRequiresPinnedTestDependencies(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "packaging", "build-inputs.json"))
	if err != nil {
		t.Fatal(err)
	}
	var lock inputs
	if err := json.Unmarshal(data, &lock); err != nil {
		t.Fatal(err)
	}
	if err := validateAndroidInputs(lock.Android); err != nil {
		t.Fatal(err)
	}
	for _, dependency := range []string{"runner", "junit"} {
		t.Run(dependency, func(t *testing.T) {
			missing := *lock.Android
			if dependency == "runner" {
				missing.TestRunner = ""
			} else {
				missing.TestJUnit = ""
			}
			if validateAndroidInputs(&missing) == nil {
				t.Fatal("unlocked Android test dependency accepted")
			}
		})
	}
}

func TestCaptureAliasContractMatchesPinnedKernel(t *testing.T) {
	worker := filepath.Join("..", "..", "third_party", "zju-connect")
	if _, err := os.Stat(filepath.Join(worker, captureAliasSource)); err != nil {
		t.Skip("kernel submodule is not checked out")
	}
	if err := verifyCaptureAliasContract(worker); err != nil {
		t.Fatal(err)
	}
}

func TestCaptureAliasContractDetectsDrift(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, captureAliasSource)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	source := "package desktop\n\nconst maxAliasTTL = 59\n\nfunc f(addresses []int) bool { return len(addresses) > 31 }\n"
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	err := verifyCaptureAliasContract(root)
	if err == nil || !strings.Contains(err.Error(), "maxAliasTTL") {
		t.Fatalf("drifted TTL was accepted: %v", err)
	}
	source = "package desktop\n\nconst maxAliasTTL = 60\n\nfunc f(addresses []int) bool { return len(addresses) > 32 }\n"
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyCaptureAliasContract(root); err != nil {
		t.Fatalf("matching contract was rejected: %v", err)
	}
}

// 只有显式 -licensed 模式才在缺省路径上读取仓库自带的公开配置。
func TestLicensedFlagDefaultsToRepositoryConfig(t *testing.T) {
	data, err := desktopLicenseBuildData(options{action: "build", profile: "desktop", licensed: true}, repoRoot(t))
	if err != nil {
		t.Fatalf("-licensed build without an explicit config: %v", err)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil {
		t.Fatalf("embedded config is not base64url: %v", err)
	}
	config, err := license.ParseDesktopBuildConfig(decoded)
	if err != nil {
		t.Fatalf("repository config does not parse: %v", err)
	}
	// 这三项必须与 cf-auth 的生产配置一致，否则客户端会拒收许可。
	if config.Issuer != "https://cf-auth.ehzyil.cc.cd" || config.ClientID != "connect-hub-desktop" {
		t.Fatalf("repository config drifted: issuer=%q clientId=%q", config.Issuer, config.ClientID)
	}
	if kid := embeddedKid(t, decoded); kid != "XfJD8aehcXadIJNE-3SvFkW_WntHV2hWuH-CMYIgj2Q" {
		t.Fatalf("repository config key drifted: kid=%q", kid)
	}
}

// 不带任何模式参数（如 bash scripts/build.sh）默认打公开版：即使环境变量或
// 仓库里存在默认授权配置，也绝不嵌入许可。
func TestDefaultBuildIsPublicWithoutLicense(t *testing.T) {
	t.Setenv("EASYCONNECT_DESKTOP_LICENSE_CONFIG", "packaging/desktop-license/hub-license.json")
	for _, o := range []options{
		{action: "build", profile: "desktop", targetOS: "windows"},
		{action: "build", profile: "desktop", targetOS: "linux"},
		{action: "build", profile: "desktop", targetOS: "darwin"},
	} {
		data, err := desktopLicenseBuildData(o, repoRoot(t))
		if err != nil {
			t.Fatalf("default public build: %v", err)
		}
		if data != "" {
			t.Fatal("default build embedded a license config without -licensed")
		}
		if mode := buildLicenseMode(o); mode != "self-use" {
			t.Fatalf("default build license mode = %q, want self-use", mode)
		}
	}
}

// 开发构建默认不嵌入配置：本地调试不该被设备授权拦住（文档也是这么写的）。
func TestDevelopmentBuildStaysUnlicensedByDefault(t *testing.T) {
	data, err := desktopLicenseBuildData(options{action: "build", profile: "desktop", development: true}, repoRoot(t))
	if err != nil {
		t.Fatalf("development build: %v", err)
	}
	if data != "" {
		t.Fatal("development build embedded the release license config")
	}
}

// -prod 是自用的正式构建：即使仓库里存在默认授权配置、或误传了配置路径，也绝不嵌入。
func TestProdBuildStaysSelfUse(t *testing.T) {
	root := repoRoot(t)
	for _, o := range []options{
		{action: "build", profile: "desktop", targetOS: "windows", prod: true},
		{action: "build", profile: "desktop", targetOS: "linux", prod: true, desktopLicensePath: "packaging/desktop-license/hub-license.json"},
	} {
		data, err := desktopLicenseBuildData(o, root)
		if err != nil {
			t.Fatalf("prod build: %v", err)
		}
		if data != "" {
			t.Fatal("prod build embedded the release license config")
		}
		if mode := buildLicenseMode(o); mode != "self-use" {
			t.Fatalf("prod license mode = %q, want self-use", mode)
		}
	}
}

func TestProdAndDevelopmentAreMutuallyExclusive(t *testing.T) {
	err := run(options{root: t.TempDir(), worker: t.TempDir(), action: "check", targetOS: "windows", arch: "amd64", prod: true, development: true})
	if err == nil || !strings.Contains(err.Error(), "-prod and -development") {
		t.Fatalf("prod + development error = %v", err)
	}
}

func TestLicensedFlagRejectsOtherModes(t *testing.T) {
	for _, o := range []options{
		{root: t.TempDir(), action: "check", targetOS: "windows", arch: "amd64", licensed: true, development: true},
		{root: t.TempDir(), action: "check", targetOS: "windows", arch: "amd64", licensed: true, prod: true},
	} {
		if err := run(o); err == nil || !strings.Contains(err.Error(), "-licensed") {
			t.Fatalf("licensed combination error = %v", err)
		}
	}
}

func TestBuildLicenseModeLabels(t *testing.T) {
	for _, tc := range []struct {
		o    options
		want string
	}{
		{options{profile: "desktop", targetOS: "linux", desktopLicenseData: "abc"}, "licensed"},
		{options{profile: "desktop", targetOS: "darwin"}, "self-use"},
		{options{profile: "android-core", targetOS: "android", development: true}, ""},
	} {
		if got := buildLicenseMode(tc.o); got != tc.want {
			t.Fatalf("buildLicenseMode(%+v) = %q, want %q", tc.o, got, tc.want)
		}
	}
}

// 显式传入的路径（例如预览包用另一份配置）必须优先于仓库默认值。
func TestDesktopLicenseExplicitPathWins(t *testing.T) {
	root := repoRoot(t)
	data, err := desktopLicenseBuildData(options{
		action: "build", profile: "desktop",
		desktopLicensePath: "packaging/desktop-license/hub-license.json",
	}, root)
	if err != nil {
		t.Fatalf("explicit path: %v", err)
	}
	if data == "" {
		t.Fatal("explicit config produced no data")
	}
}

// 授权模式（-licensed）缺少配置文件时必须拒绝打包；默认公开模式不需要配置。
func TestDesktopLicenseMissingConfigFailsReleaseBuild(t *testing.T) {
	empty := t.TempDir()
	if _, err := desktopLicenseBuildData(options{action: "build", profile: "desktop", licensed: true}, empty); err == nil {
		t.Fatal("licensed build accepted a missing license configuration")
	}
	if data, err := desktopLicenseBuildData(options{action: "build", profile: "desktop"}, empty); err != nil || data != "" {
		t.Fatalf("default public build: data=%q err=%v", data, err)
	}
	// 开发构建允许没有配置。
	if data, err := desktopLicenseBuildData(options{action: "build", profile: "desktop", development: true}, empty); err != nil || data != "" {
		t.Fatalf("development build: data=%q err=%v", data, err)
	}
}

// 非桌面 profile 不能因为仓库里存在授权配置就失败：android-core 的正式构建
// 也走 buildtool，而授权配置只属于桌面 profile（CI 上真实踩过）。
func TestNonDesktopProfileIgnoresLicenseConfig(t *testing.T) {
	for _, target := range []options{
		{action: "build", profile: "android-core", targetOS: "android"},
		{action: "build", profile: "android-core", targetOS: "android", development: true},
	} {
		data, err := desktopLicenseBuildData(target, repoRoot(t))
		if err != nil {
			t.Fatalf("profile %q: %v", target.profile, err)
		}
		if data != "" {
			t.Fatalf("profile %q embedded a desktop license config", target.profile)
		}
	}
	// 显式传了配置却用非桌面 profile：仍然要拒绝，避免把桌面许可嵌进别的产物。
	if _, err := desktopLicenseBuildData(options{
		action: "build", profile: "android-core", targetOS: "android",
		desktopLicensePath: "packaging/desktop-license/hub-license.json",
	}, repoRoot(t)); err == nil {
		t.Fatal("android profile accepted an explicit desktop license config")
	}
}

// repoRoot 返回本仓库根目录（main_test.go 位于 scripts/buildtool）。
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// embeddedKid 从打包配置里算出验签公钥的 RFC 7638 缩略图。
func embeddedKid(t *testing.T, config []byte) string {
	t.Helper()
	var parsed struct {
		PublicKeys []string `json:"publicKeys"`
	}
	if err := json.Unmarshal(config, &parsed); err != nil || len(parsed.PublicKeys) != 1 {
		t.Fatalf("unexpected publicKeys: %v", err)
	}
	block, rest := pem.Decode([]byte(parsed.PublicKeys[0]))
	if block == nil || len(rest) != 0 {
		t.Fatal("public key is not a single PEM block")
	}
	parsedKey, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	key, ok := parsedKey.(*rsa.PublicKey)
	if !ok {
		t.Fatal("public key is not RSA")
	}
	canonical, err := json.Marshal(map[string]string{
		"kty": "RSA",
		"n":   base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
	})
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(canonical)
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

// 发行版打包的 Go 带实验后缀（Fedora: go1.27.4-X:nodwarf5），仍然是同一个 1.27.4。
func TestGoVersionGateAcceptsDistroSuffixes(t *testing.T) {
	for _, scenario := range []struct {
		found string
		want  bool
	}{
		{"go1.27.4", true},
		{"go1.27.4-X:nodwarf5", true},
		{"go1.27.4-2.fc45", true},
		{"go1.27.3", false},
		{"go1.27.40", false},
		{"go1.28", false},
		{"devel go1.27-abcdef", false},
		{"", false},
	} {
		if got := goVersionMatches("1.27.4", scenario.found); got != scenario.want {
			t.Fatalf("goVersionMatches(%q) = %v, want %v", scenario.found, got, scenario.want)
		}
	}
}
