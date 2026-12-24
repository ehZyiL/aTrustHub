# AGENTS.md —— 本项目的 AI 协作约定

给在本仓库里干活的 AI agent（人也可以照着做）。与用户当次的明确要求冲突时，以用户为准；
除此之外按本文件执行。这里的每条都是本仓库真实存在的命令、门禁与坑，改动前先读。

`README.md` 面向使用者，`docs/` 面向"现在到底是怎么实现的"，本文件只讲**怎么干活**。

---

## 1. 项目速览

- 主模块 `github.com/ehzyil/connect-hub`（仓库根，纯 Go，无 cgo、无前端构建）。
- 桌面壳 `cmd/connect-hub` + `internal/desktop`（mygo 原生窗口）。
- 同名构建产出的四个子组件：`connect-hub-worker`（内核子模块）、`cmd/app-helper`（提权抓包助手）、
  `cmd/app-relay`（局域网分享/导入/DNS-SD 边车）、`cmd/app-cleanup`（清理 CLI，仅 Windows）。
- Android：`android/`（Kotlin + Compose）+ 同一套 Go 核心，额外入口 `cmd/app-core`、
  `cmd/android-probe`。见 [android/README.md](android/README.md)。
- 内核是子模块 `third_party/zju-connect`，**提交被 `packaging/build-inputs.json` 的 `kernel_commit` 锁死**，
  构建会比对 gitlink、`.gitmodules` URL 和子模块 HEAD。
- 平台支持：Windows（系统代理/应用接管/全局 TUN）、Linux（应用接管）、macOS（系统代理/全局 TUN）、
  Android（VpnService）。能力矩阵以 [docs/README.md](docs/README.md) 为准。

## 2. 构建

```sh
git submodule update --init --recursive          # 内核必须等于 kernel_commit
export GO=/absolute/path/to/go1.27.4/bin/go      # 默认 go 不符时必须指定，见 §5

bash scripts/build.sh                            # 不带参数默认打 prod 公开版 → build/prod/（干净树，不嵌许可）
bash scripts/build.sh -prod                       # 与不带参数等价；加 -licensed 才打授权模式版本
bash scripts/build.sh -development               # 本机调试构建 → build/debug/（允许未提交改动，development=true）
bash scripts/build.sh -prod -action check         # 只跑门禁（版本/gitlink/契约/模块清单）

bash scripts/package-linux.sh                    # → build/connect-hub-linux-<arch>(.tar.gz)
GOARCH=arm64 bash scripts/package-mac.sh         # → Connect Hub.app / .tar.gz / .dmg
bash scripts/package-windows.sh                  # → .zip（+ makensis packaging/windows/installer.nsi 出 Setup.exe）
EASYCONNECT_BUNDLE_PROFILE=test bash scripts/package-windows.sh   # 带抓包自测工具的测试包

./scripts/android.sh check                       # 桌面之外的独立门禁：JDK/SDK/内核
./scripts/android.sh build                       # debug APK + 原生收据
./scripts/android.sh test --variant all          # 两种候选 + 本地单测 + 两种 lint
```

- 打包脚本 `package-*.sh` 默认使用 `EASYCONNECT_BUILD_MODE=prod`（公开版：干净源码、
  `build-manifest.json` 记 `development: false`、`license_mode: self-use`，不嵌入桌面运行许可）。
  本地调试临时包用 `EASYCONNECT_BUILD_MODE=development`（或旧的 `EASYCONNECT_DEVELOPMENT_BUILD=1`），
  产物记 `development: true`，**不能当发布证据**；显式打渠道授权包用 `EASYCONNECT_BUILD_MODE=licensed`。
- Windows 打包依赖 `pwsh` 与 NSIS，实际只在 Windows/CI 上跑。
- 桌面端构建器是 `scripts/buildtool`（Go 程序），不要绕过它直接 `go build` 出发布产物。

## 3. 每次改完必须验证

```sh
go build ./... && go vet ./...
GOWORK=off go test -mod=readonly ./...
go -C third_party/zju-connect test -mod=readonly ./...        # 内核是独立模块
GOWORK=off go test -race -mod=readonly ./internal/workeripc ./internal/vpn   # 高频 IPC

# 格式门禁（CI 同口径，third_party 是上游格式，不参与）
gofmt -l $(git ls-files '*.go' | grep -v '^third_party/')     # 必须无输出

# 协议单源化
go run ./internal/workeripc/cmd/protogen -check \
  -src third_party/zju-connect/internal/desktop/protocol.go -out ./internal/workeripc/protocol.go
```

改到 Android 相关时，另外跑 `python3 -m unittest discover -s scripts -p test_android.py -v` 与
`./scripts/android.sh test --variant all`。

新增行为要有测试；UI 逻辑优先在 controller/`*_view` 层测，别依赖真实窗口（`scripts/test-share-ui.ps1`
那种 `-overlay` 探针只在需要真实渲染时用）。

## 4. 绝对禁忌

1. **不要为了让检查通过而改检查。** `scripts/buildtool` 的版本/gitlink/模块/capture-alias 校验、
   协议常量、收据字段都是可信度的一部分，改它们等于把门禁关掉。
2. **不要直接改 `third_party/zju-connect` 的已提交内容。** 换内核的唯一路径：内核仓库改并推到
   fork → 更新 `packaging/build-inputs.json` 的 `kernel_commit` → `git add third_party/zju-connect`
   → 同一次提交里完成。内核提交没推上去，CI 的 `submodules: recursive` 检出会失败。
3. **不要手工拼接发布包。** GUI、worker、助手、relay、cleanup 必须是同一次构建的产物；
   混用旧组件会被协议号拒绝。
4. **不要强杀提权助手/relay 之后不管现场。** Linux 助手的生命周期归
   `connect-hub-capture@<uid>.socket`：首次连接时 systemd 拉起
   `connect-hub-capture@<uid>.service`，空闲约 25 秒后助手自行退出，
   `ExecStopPost` 会用 `--recover` 回收网络规则。强杀后手动跑
   `/usr/local/libexec/connect-hub-capture --uid=<uid> --recover`；正常路径是界面退出或
   `systemctl stop`。**不要把 `.socket` 单元改回 `enable` 服务**，那会让 root 进程常驻；
   改 `Serve` 的监听方式时要同时跑 `scripts/test-helper-setup-linux.sh`。
5. **手机上存着用户数据时禁止 `connectedDebugAndroidTest`**（它会卸载应用，Keystore 密钥无法备份恢复）。
   设备测试一律走 `./scripts/android.sh device-test`，它先 `run-as tar` 备份到仓库外 0700 目录。
6. **不要把秘密写进仓库或日志**：签名材料、keystore、口令、token 只放仓库外，用环境变量注入。
7. **不要改用户的 `config.json`/数据目录**。要试配置就 `CONNECT_HUB_HOME=/tmp/xxx` 另起一个。
8. **不要提交构建产物**（`build/`、`.cache/`、`android/app/build/`、APK、收据都已 ignore），
   也不要顺手删别人的 `build/`——里面可能正是用户在跑的包。
9. **不要在没被要求时打 tag / 发 Release / 推送远端仓库**。
10. **不要用 `go run .`**：根目录没有 `main`，入口是 `./cmd/connect-hub`。

## 5. 运行、日志与排错

- 数据目录解析顺序：`CONNECT_HUB_HOME` → `EASYCONNECT_HOME` → `os.UserConfigDir()/connect-hub`
  （Linux `~/.config/connect-hub`，macOS `~/Library/Application Support/connect-hub`，
  Windows `%AppData%\connect-hub`）。里面有 `app.log`（应用日志）和 `stderr.log`（进程
  stdout/stderr，panic 堆栈落这里）。
- **"双击没反应"先看 `stderr.log`**，不要盯着终端：桌面版启动后把自己的输出重定向到文件了。
- **单实例锁**：第二个实例会静默退出（exit 0）并唤醒已有窗口。验证新构建前先彻底退出旧进程，
  否则看起来像"改动没生效"。
- **退出会询问**：`OnBeforeQuit` 有确认对话框，SIGTERM/Ctrl-C 只触发询问、不会跳过；脚本里要强杀用
  `pkill -KILL -x connect-hub`，但**不要**把硬杀当成正常退出的验证。
- **Go 版本门禁是精确字符串匹配**：`go env GOVERSION` 必须等于 `build-inputs.json` 的 `go`
  （当前 `go1.27.4`）。发行版重编译的 Go 会带后缀（如 Fedora 的 `go1.27.4-X:nodwarf5`）而被拒；
  正解是装官方工具链并 `GO=/abs/path/to/go1.27.4/bin/go`，不要放宽门禁。
- 组件协议失配会直接拒绝运行，排查时先确认版本：worker IPC **8**、Windows 助手 **7**、
  Linux 助手 **11**、清理 CLI **3** + 能力 `cleanup-task-v2`、relay 边车 `relay-process-v3`。
- 本地未跟踪的 `.unipi/`（工具状态）会让门禁判脏；用 `-development`，不要把它提交进去。

## 6. 三处不能不同步的"锁"

| 位置 | 内容 |
|---|---|
| `packaging/build-inputs.json` | `go`、`kernel_repository`/`kernel_commit`、Android 的 JDK/SDK/Gradle/AGP/Kotlin/Compose 版本 |
| `internal/desktop/app.go` | `version` 与 `appBuild`（两处一起改，否则"关于"、启动日志、更新检查互相对不上） |
| `android/app/build.gradle.kts` | `versionCode` / `versionName` |

协议常量（上表那些版本号）属于兼容性契约：改动必须同时改对端实现、打包脚本里的断言
（`scripts/package-*.sh` 的 `--protocol-version` 校验）以及 `docs/README.md` 的核实基线表。

## 7. 代码与提交约定

- **Go**：gofmt 是硬门禁；新增依赖要克制——`buildtool` 会记录并校验两个模块的清单，
  Hub 与 Worker 都必须指向子模块里的补丁 uTLS。
- **Kotlin**：4 空格、`kotlin.code.style=official`；仓库没有接入 ktlint/spotless，
  改动跟随周围风格，**不要整文件重排**（会产生无法验证的大 diff）。
- **Shell**：`set -euo pipefail`，脚本根路径用 `$(dirname "${BASH_SOURCE[0]}")/..` 推导。
- **Python**：`scripts/android.py` 是唯一实现，`android.sh`/`android.ps1` 只是包装；
  失败信息要脱敏，不打印设备输出、签名材料。
- **提交信息**：`type(scope): 概述`（feat/fix/test/build/ci/docs/refactor），正文写背景、
  改动点与验证方式；一个提交只做一件事，不夹带无关格式化。
- 中文只出现在面向用户的文案与文档里；标识符、日志键、协议字段用英文。

## 8. 测试矩阵

| 层级 | 命令 | 备注 |
|---|---|---|
| Go 单测 | `GOWORK=off go test -mod=readonly ./...` | 含 `tests/e2e`（会编译并驱动真实 worker） |
| 内核单测 | `go -C third_party/zju-connect test -mod=readonly ./...` | 独立模块，`GOWORK=off` |
| 竞态 | `go test -race ./internal/workeripc ./internal/vpn ...` | CI 对共享核心跑 `-race` |
| Android 本地 | `./scripts/android.sh test --variant all` | JVM 单测 + `lintDebug`/`lintRelease` + 测试 APK |
| Android 设备 | `./scripts/android.sh device-test --development [--serial S]` | 备份 → `adb install -r -t` → `am instrument -w -r` |
| Android 真实 TUN | `... --class io.github.ehzyil.connecthub.core.AndroidVPNTest --platform-vpn` | 需解锁 + 系统 VPN 授权 |
| 特权 Linux | `bash scripts/test-alias-linux.sh` 等 | 默认 `t.Skip`，清单与前置条件见 [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) §7.4 |

跳过（skip）不等于通过：设备测试零通过或出现跳过都算失败，只有显式 `--allow-skips` 才放行。

## 9. 发版与 CI

- [.github/workflows/build.yml](.github/workflows/build.yml)：Windows / Linux / macOS(arm64+amd64) /
  Android 四个打包 job + release job。触发只有两种：推 `v*` 标签，或手动派发并 `create_release=true`。
- [.github/workflows/android-core.yml](.github/workflows/android-core.yml)：按路径在 PR 上跑共享核心
  `-race`、脚本单测与 APK 候选。
- `gh workflow run` 需要 PAT 具备 **Actions: write**；`gh release delete`、API 建 tag 需要 **Contents: write**。
  缺权限时的可行替代：用 SSH 推 `v*` 标签触发（打包 + 发布一步到位）。
- 新标签必须落在实际构建的提交上：release 步骤已设 `target_commitish: ${{ github.sha }}`，
  否则 GitHub 会把标签指到默认分支，Release 的源码包和产物就对不上。
- Release 资产：Windows zip + Setup.exe、Linux tar.gz、macOS 两个 arch 的 dmg + tar.gz、
  Android debug/签名 release 两个 APK、三份收据与依赖清单。Android 发布需要 [四项签名 Secrets](android/README.md#github-actions-签名)。
- 内核提交先推 fork 再推产品分支，否则 CI 检出子模块失败。

## 10. 文档维护

- `docs/README.md` 是索引 + 核实基线（协议号、工具链锁、平台能力矩阵）：改了这些必须同步。
- `docs/DEVELOPMENT.md` 是操作手册：新增脚本、构建入口、排错经验都写进去。
- `docs/` 只写**代码能证明**的结论，并给出代码位置；只能实机验证的标"待实机"，不要写成"已支持"。
- 用户可见的行为变化要同步 `README.md` 与对应的 `docs/*-QUICKSTART.md`；Android 侧同步
  [android/README.md](android/README.md)。
- 结论变化时优先改现有 `docs/design/` 或手册文档，不要新增又一份带日期的过程记录；
  长期有效的设计与边界写进 `docs/design/`，版本变更写进 `docs/releases/`，一次性方案草稿或实测日志放 PR/Issue。
