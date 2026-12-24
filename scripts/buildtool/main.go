// Command buildtool is the common binary builder for local development and packaging.
// Hub, Worker and patched uTLS all come from one pinned kernel submodule.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/ehzyil/connect-hub/internal/license"
)

type inputs struct {
	Go               string         `json:"go"`
	KernelRepository string         `json:"kernel_repository"`
	KernelCommit     string         `json:"kernel_commit"`
	Android          *androidInputs `json:"android,omitempty"`
}

type options struct {
	root, worker, out, inputPath, targetOS, arch, action string
	profile                                              string
	development                                          bool
	prod                                                 bool
	licensed                                             bool
	desktopLicensePath, desktopLicenseData               string
}

type source struct {
	Commit string   `json:"commit"`
	Dirty  []string `json:"dirty,omitempty"`
}

type manifest struct {
	Schema         int                 `json:"schema"`
	Inputs         inputs              `json:"inputs"`
	InputSHA256    string              `json:"inputs_sha256"`
	Hub            source              `json:"hub"`
	Worker         source              `json:"worker"`
	Go             string              `json:"go"`
	Target         string              `json:"target"`
	GOWORK         string              `json:"gowork"`
	BuildFlags     []string            `json:"build_flags"`
	ComponentFlags map[string][]string `json:"component_flags,omitempty"`
	Components     []string            `json:"components"`
	SHA256         map[string]string   `json:"sha256"`
	Development    bool                `json:"development"`
	LicenseMode    string              `json:"license_mode,omitempty"`
}

type module struct {
	Path, Version, Dir string
	Replace            *module
}

func main() {
	var o options
	flag.StringVar(&o.root, "root", ".", "Hub source checkout")
	flag.StringVar(&o.worker, "worker", "", "compatibility flag; must name third_party/zju-connect inside this checkout")
	flag.StringVar(&o.out, "out", "", "output directory, relative to Hub root (default: build/prod for public/licensed builds, build/debug for -development)")
	flag.StringVar(&o.inputPath, "inputs", "packaging/build-inputs.json", "locked build inputs, relative to Hub root")
	flag.StringVar(&o.targetOS, "os", runtime.GOOS, "target OS")
	flag.StringVar(&o.arch, "arch", runtime.GOARCH, "target architecture")
	flag.StringVar(&o.action, "action", "build", "build or check (validate inputs and record module lists)")
	flag.StringVar(&o.profile, "profile", "desktop", "component set: desktop, android-probe or android-core")
	flag.BoolVar(&o.development, "development", false, "allow and record dirty Hub sources; kernel submodule must still match the lock")
	flag.BoolVar(&o.prod, "prod", false, "production public build (default): clean sources, development=false and no desktop license embedded")
	flag.BoolVar(&o.licensed, "licensed", false, "explicit license-enabled build: embed desktop license config and require a clean source tree")
	flag.StringVar(&o.desktopLicensePath, "desktop-license-config", "", "public desktop license config JSON (embedded only with -licensed or explicit flag)")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "build: unexpected positional arguments")
		os.Exit(2)
	}
	if err := run(o); err != nil {
		fmt.Fprintln(os.Stderr, "build:", err)
		os.Exit(1)
	}
}

func run(o options) error {
	if o.action != "build" && o.action != "check" {
		return errors.New("-action must be build or check")
	}
	if o.prod && o.development {
		return errors.New("-prod and -development cannot be used together")
	}
	if o.licensed && (o.development || o.prod) {
		return errors.New("-licensed cannot be combined with -development or -prod")
	}
	if err := validateProfile(o); err != nil {
		return err
	}
	if o.targetOS != "windows" && o.targetOS != "linux" && o.targetOS != "darwin" && o.targetOS != "android" {
		return fmt.Errorf("unsupported OS %q", o.targetOS)
	}
	if o.arch != "amd64" && o.arch != "arm64" {
		return fmt.Errorf("unsupported architecture %q", o.arch)
	}
	var err error
	o.root, err = filepath.Abs(o.root)
	if err != nil {
		return err
	}
	if o.worker == "" {
		o.worker = filepath.Join(o.root, "third_party", "zju-connect")
	}
	o.worker, err = filepath.Abs(o.worker)
	if err != nil {
		return err
	}
	if !samePath(o.worker, filepath.Join(o.root, "third_party", "zju-connect")) {
		return errors.New("Hub and Worker must use the same third_party/zju-connect submodule; external -worker overrides are no longer supported")
	}
	if o.out == "" {
		if o.development {
			o.out = "build/debug"
		} else {
			o.out = "build/prod"
		}
	}
	o.out = fromRoot(o.root, o.out)
	o.inputPath = fromRoot(o.root, o.inputPath)
	o.desktopLicenseData, err = desktopLicenseBuildData(o, o.root)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(o.inputPath)
	if err != nil {
		return err
	}
	var lock inputs
	if err := json.Unmarshal(data, &lock); err != nil {
		return err
	}
	if lock.Go == "" || !objectID(lock.KernelCommit) || lock.KernelRepository == "" {
		return errors.New("build inputs must pin Go and kernel repository/commit")
	}
	if o.targetOS == "android" {
		if err := validateAndroidInputs(lock.Android); err != nil {
			return err
		}
	}
	goTool := os.Getenv("GO")
	if goTool == "" {
		goTool = "go"
	}
	goVersion, err := output(o.root, hostEnv(), goTool, "env", "GOVERSION")
	if err != nil {
		return err
	}
	foundGo := strings.TrimSpace(string(goVersion))
	if !goVersionMatches(lock.Go, foundGo) {
		return fmt.Errorf("Go must be %s (found %s)", lock.Go, foundGo)
	}
	if foundGo != "go"+strings.TrimPrefix(lock.Go, "go") {
		// 发行版打包的 Go 会带实验后缀（Fedora: go1.27.4-X:nodwarf5）。
		// 它是同一个 1.27.4，且发布包本来就用 -s -w 剥掉 DWARF，不必拦。
		fmt.Printf("note: Go %s accepted as %s (distro build)\n", foundGo, lock.Go)
	}
	hub, err := inspectSource(o.root, true)
	if err != nil {
		return err
	}
	if err := validateKernelCheckout(o.root, o.worker, lock); err != nil {
		return err
	}
	worker, err := inspectSource(o.worker, false)
	if err != nil {
		return err
	}
	if !o.development && len(hub.Dirty) != 0 {
		return fmt.Errorf("Hub has uncommitted inputs; commit them or use -development: %v", hub.Dirty)
	}
	if worker.Commit != lock.KernelCommit || len(worker.Dirty) != 0 {
		return fmt.Errorf("kernel must be clean at %s; found %s, dirty=%v", lock.KernelCommit, worker.Commit, worker.Dirty)
	}
	if err := execute(o.root, hostEnv(), goTool, "run", "./internal/workeripc/cmd/protogen", "-check", "-src", filepath.Join(o.worker, "internal/desktop/protocol.go"), "-out", "./internal/workeripc/protocol.go"); err != nil {
		return err
	}
	if err := verifyCaptureAliasContract(o.worker); err != nil {
		return err
	}
	hubModules, err := output(o.root, hostEnv(), goTool, "list", "-m", "-json", "all")
	if err != nil {
		return err
	}
	workerModules, err := output(o.worker, hostEnv(), goTool, "list", "-m", "-json", "all")
	if err != nil {
		return err
	}
	if err := validateModules(hubModules, workerModules, o.root, o.worker); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(o.out, "core"), 0o755); err != nil {
		return err
	}
	// A failed rebuild must never leave the previous success manifest beside
	// partially replaced binaries. Packaging uses a fresh staging directory.
	if err := os.Remove(filepath.Join(o.out, "build-manifest.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	m := manifest{
		Schema: 2, Inputs: lock, InputSHA256: digest(data), Hub: hub, Worker: worker,
		Go: lock.Go, Target: o.targetOS + "/" + o.arch, GOWORK: "off", Development: o.development,
		LicenseMode: buildLicenseMode(o),
		BuildFlags:  []string{"-mod=readonly", "-trimpath", "-buildvcs=false"},
		SHA256:      map[string]string{},
	}
	for name, content := range map[string][]byte{"desktop-modules.json": hubModules, "worker-modules.json": workerModules} {
		if err := os.WriteFile(filepath.Join(o.out, name), content, 0o644); err != nil {
			return err
		}
		m.SHA256[name] = digest(content)
	}
	if o.action == "build" {
		if err := buildBinaries(o, goTool, &m); err != nil {
			return err
		}
	}
	content, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(o.out, "build-manifest.json"), append(content, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: %s; Hub %s; Worker %s; GOWORK=off; %s\n", o.action, m.Target, hub.Commit, worker.Commit, o.out)
	return nil
}

// buildLicenseMode 在桌面构建收据中记录许可模式，便于核对二进制是否带运行许可门禁。
func buildLicenseMode(o options) string {
	if (o.profile != "desktop" && o.profile != "") || o.targetOS == "android" {
		return ""
	}
	if o.desktopLicenseData != "" {
		return "licensed"
	}
	return "self-use"
}

// defaultDesktopLicensePath 是仓库自带的公开授权配置，仅在显式 -licensed
// 且未指定其他路径时作为缺省配置使用。默认构建（bash scripts/build.sh 无参数
// 或 -prod）永远是公开版，不嵌入任何许可配置。
const defaultDesktopLicensePath = "packaging/desktop-license/hub-license.json"

func desktopLicenseBuildData(o options, root string) (string, error) {
	// 显式 -prod 同样强制公开：忽略任何许可配置路径。
	if o.prod {
		return "", nil
	}
	path := o.desktopLicensePath
	if o.licensed {
		if path == "" {
			path = strings.TrimSpace(os.Getenv("EASYCONNECT_DESKTOP_LICENSE_CONFIG"))
		}
		if path == "" {
			path = defaultDesktopLicensePath
		}
	} else if path == "" {
		// 默认公开构建与 -development 构建均不读环境变量、不自动读仓库配置，
		// 只有显式传 -desktop-license-config 文件路径时才嵌入（用于调试或定制）。
		return "", nil
	}
	if o.profile != "desktop" || o.targetOS == "android" {
		return "", errors.New("desktop license configuration requires the desktop profile")
	}
	publicConfig, err := os.ReadFile(fromRoot(root, path))
	if err != nil {
		if o.licensed {
			return "", fmt.Errorf("-licensed requires a desktop license configuration (looked for %s): %w", path, err)
		}
		return "", err
	}
	if _, err := license.ParseDesktopBuildConfig(publicConfig); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(publicConfig), nil
}

func buildBinaries(o options, goTool string, m *manifest) error {
	if o.targetOS == "android" {
		return buildAndroidProbe(o, goTool, m)
	}
	ext := ""
	ldflags := "-s -w"
	if o.targetOS == "windows" {
		ext = ".exe"
		ldflags += " -H=windowsgui"
		icon := filepath.Join(o.root, "cmd", "connect-hub", "appicon_windows_"+o.arch+".syso")
		f, err := os.OpenFile(icon, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return fmt.Errorf("reserve generated icon (another build may be running): %w", err)
		}
		_ = f.Close()
		defer os.Remove(icon)
		if err := execute(o.root, hostEnv(), goTool, "run", "./cmd/appicon", "-icon", "resources/icon.png", "-arch", o.arch, "-out", icon); err != nil {
			return err
		}
	}
	m.BuildFlags = append(m.BuildFlags, "-ldflags="+ldflags, "CGO_ENABLED=0")
	targets := []struct{ dir, pkg, name string }{
		{o.root, "./cmd/connect-hub", "connect-hub"},
		{o.worker, "./cmd/connect-hub-worker", "core/connect-hub-worker"},
	}
	if o.targetOS != "darwin" {
		targets = append(targets, struct{ dir, pkg, name string }{o.root, "./cmd/app-helper", "core/connect-hub-capture"})
	}
	targets = append(targets, struct{ dir, pkg, name string }{o.root, "./cmd/app-relay", "core/connect-hub-relay"})
	if o.targetOS == "windows" {
		targets = append(targets, struct{ dir, pkg, name string }{o.root, "./cmd/app-cleanup", "core/connect-hub-cleanup"})
	}
	for _, target := range targets {
		name := target.name + ext
		targetFlags := ldflags
		if target.pkg == "./cmd/app-cleanup" || target.pkg == "./cmd/app-relay" {
			targetFlags = "-s -w"
		} // Strip symbols from standalone child binaries.
		if target.pkg == "./cmd/connect-hub" && o.desktopLicenseData != "" {
			targetFlags += " -X github.com/ehzyil/connect-hub/internal/desktop.desktopLicenseBuild=" + o.desktopLicenseData
		}
		if target.pkg == "./cmd/connect-hub-worker" && o.desktopLicenseData != "" {
			targetFlags += " -X main.desktopLicenseBuild=" + o.desktopLicenseData
		}
		if (target.pkg == "./cmd/app-helper" || target.pkg == "./cmd/app-relay" || target.pkg == "./cmd/app-cleanup") && o.desktopLicenseData != "" {
			targetFlags += " -X main.desktopLicenseBuild=" + o.desktopLicenseData
		}
		if m.ComponentFlags == nil {
			m.ComponentFlags = make(map[string][]string)
		}
		m.ComponentFlags[name] = []string{"-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=" + targetFlags, "CGO_ENABLED=0"}
		args := []string{"build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=" + targetFlags, "-o", filepath.Join(o.out, filepath.FromSlash(name)), target.pkg}
		if err := execute(target.dir, buildEnv(map[string]string{"GOOS": o.targetOS, "GOARCH": o.arch}), goTool, args...); err != nil {
			return err
		}
		binary, err := os.ReadFile(filepath.Join(o.out, filepath.FromSlash(name)))
		if err != nil {
			return err
		}
		m.Components = append(m.Components, name)
		m.SHA256[name] = digest(binary)
	}
	if err := os.MkdirAll(filepath.Join(o.out, "resources"), 0o755); err != nil {
		return err
	}
	icon, err := os.ReadFile(filepath.Join(o.root, "resources/icon.png"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(o.out, "resources/icon.png"), icon, 0o644); err != nil {
		return err
	}
	return stageLinuxHelperAssets(o)
}

// stageLinuxHelperAssets 把接管助手的安装文件放进产出目录。
//
// 应用要从「可执行文件所在目录」调用 install-capture-helper.sh 来安装/更新
// 系统助手（见 internal/capture/setup_linux.go 的 installCommand）。发布包由
// package-linux.sh 复制这些文件，开发构建过去没有，于是 build/debug 里跑起来的
// 程序既装不了也换不掉助手：本机装着正式包助手时，开发构建会一直被它的运行
// 许可拒绝，界面上还只能说「当前目录缺少完整安装文件」。这里补齐同一组文件。
func stageLinuxHelperAssets(o options) error {
	if o.targetOS != "linux" || o.profile != "desktop" || o.action != "build" {
		return nil
	}
	files := []struct {
		name string
		mode os.FileMode
	}{
		{"install-capture-helper.sh", 0o755},
		{"uninstall-capture-helper.sh", 0o755},
		{"connect-hub-capture@.service", 0o644},
		{"connect-hub-capture@.socket", 0o644},
	}
	for _, file := range files {
		data, err := os.ReadFile(fromRoot(o.root, filepath.Join("packaging", "linux", file.name)))
		if err != nil {
			return fmt.Errorf("stage %s: %w", file.name, err)
		}
		target := filepath.Join(o.out, file.name)
		if err := os.WriteFile(target, data, file.mode); err != nil {
			return err
		}
		if err := os.Chmod(target, file.mode); err != nil {
			return err
		}
	}
	return nil
}

// goVersionMatches 只比对核心版本号：发行版打包的 Go 会在后面挂实验标记
// （如 go1.27.4-X:nodwarf5），那是同一个工具链，不该让本地构建直接失败。
func goVersionMatches(pinned, found string) bool {
	core := strings.TrimPrefix(strings.TrimSpace(found), "go")
	for index, character := range core {
		if !(character >= '0' && character <= '9') && character != '.' {
			core = core[:index]
			break
		}
	}
	return core == strings.TrimPrefix(strings.TrimSpace(pinned), "go")
}

func fromRoot(root, name string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return filepath.Join(root, name)
}

func objectID(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 20
}

func inspectSource(root string, allowWorkspace bool) (source, error) {
	commit, err := output(root, nil, "git", "rev-parse", "HEAD")
	if err != nil {
		return source{}, err
	}
	status, err := output(root, nil, "git", "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return source{}, err
	}
	var dirty []string
	for _, entry := range strings.Split(string(status), "\x00") {
		if entry == "" {
			continue
		}
		if allowWorkspace && (entry == "?? go.work" || entry == "?? go.work.sum") {
			continue // Explicit GOWORK=off excludes these local inputs.
		}
		dirty = append(dirty, entry)
	}
	return source{Commit: strings.TrimSpace(string(commit)), Dirty: dirty}, nil
}

func modules(data []byte) (map[string]module, error) {
	result := map[string]module{}
	d := json.NewDecoder(bytes.NewReader(data))
	for {
		var m module
		err := d.Decode(&m)
		if errors.Is(err, io.EOF) {
			return result, nil
		}
		if err != nil {
			return nil, err
		}
		result[m.Path] = m
	}
}

func validateModules(hubData, workerData []byte, root, worker string) error {
	hub, err := modules(hubData)
	if err != nil {
		return err
	}
	work, err := modules(workerData)
	if err != nil {
		return err
	}
	const utls = "github.com/refraction-networking/utls"
	const kernel = "github.com/mythologyli/zju-connect"
	if m, ok := hub[utls]; !ok || m.Replace == nil || !samePath(m.Replace.Dir, filepath.Join(worker, "third_party/utls")) {
		return errors.New("Hub must use the kernel submodule's patched uTLS")
	}
	if m, ok := hub[kernel]; !ok || m.Replace == nil || !samePath(m.Replace.Dir, filepath.Join(root, "third_party/zju-connect")) {
		return errors.New("Hub must use its kernel submodule")
	}
	if m, ok := work[utls]; !ok || m.Replace == nil || !samePath(m.Replace.Dir, filepath.Join(worker, "third_party/utls")) {
		return errors.New("Worker must use its patched uTLS")
	}
	if m, ok := work[kernel]; !ok || m.Replace != nil || !samePath(m.Dir, worker) {
		return errors.New("Worker main module must be the kernel submodule")
	}
	return nil
}

func validateKernelCheckout(root, kernel string, lock inputs) error {
	if _, err := os.Stat(filepath.Join(kernel, ".git")); err != nil {
		return errors.New("kernel submodule is not initialized; run git submodule update --init --recursive")
	}
	entry, err := output(root, nil, "git", "ls-files", "--stage", "--", "third_party/zju-connect")
	if err != nil {
		return err
	}
	if string(entry) != "160000 "+lock.KernelCommit+" 0\tthird_party/zju-connect\n" {
		return errors.New("kernel gitlink differs from packaging/build-inputs.json")
	}
	repository, err := output(root, nil, "git", "config", "-f", ".gitmodules", "--get", "submodule.third_party/zju-connect.url")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(repository)) != "https://github.com/"+lock.KernelRepository+".git" {
		return errors.New("kernel submodule repository differs from packaging/build-inputs.json")
	}
	return nil
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// Override each environment key exactly once, including Windows' case-insensitive
// keys. Caller GOFLAGS/GOWORK/GOOS must not change either tools or compilation.
func buildEnv(extra map[string]string) []string {
	values := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			if runtime.GOOS == "windows" {
				key = strings.ToUpper(key)
			}
			values[key] = value
		}
	}
	for key, value := range map[string]string{
		"GOWORK": "off", "GOFLAGS": "-mod=readonly", "GOTOOLCHAIN": "local",
		"GOOS": runtime.GOOS, "GOARCH": runtime.GOARCH, "CGO_ENABLED": "0",
		"GOEXPERIMENT": "", "GOAMD64": "v1", "GOARM64": "v8.0",
	} {
		values[key] = value
	}
	for key, value := range extra {
		values[key] = value
	}
	var env []string
	for key, value := range values {
		env = append(env, key+"="+value)
	}
	sort.Strings(env)
	return env
}

func hostEnv() []string { return buildEnv(nil) }

func output(dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %v in %s: %w\n%s", name, args, dir, err, stderr.String())
	}
	return data, nil
}

func execute(dir string, env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %v in %s: %w", name, args, dir, err)
	}
	return nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
