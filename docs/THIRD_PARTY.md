# 第三方组件与许可证说明

本文列出项目仓库中可核对的主要组件来源，并提供许可证所在位置。它是开发与分发时的索引，不替代各许可证原文，也不构成对所有传递依赖的完整法律审计。

## 项目自身与上游内核

| 组件 | 位置 | 许可证／说明 |
|---|---|---|
| Connect Hub 项目代码 | 仓库根目录 | [`LICENSE`](../LICENSE)，GNU AGPL v3 |
| ZJU-Connect 内核（含 EasyConnect／aTrust 协议实现） | `third_party/zju-connect` 子模块 | [`third_party/zju-connect/LICENSE`](../third_party/zju-connect/LICENSE)，GNU AGPL v3；上游仓库为 `github.com/mythologyli/zju-connect`，当前提交由 [`packaging/build-inputs.json`](../packaging/build-inputs.json) 锁定 |
| patched uTLS | `third_party/zju-connect/third_party/utls` | [`LICENSE`](../third_party/zju-connect/third_party/utls/LICENSE)（BSD 3-Clause 风格，Go Authors 版权声明）及 [`EASYCONNECT_PATCH.md`](../third_party/zju-connect/third_party/utls/EASYCONNECT_PATCH.md) |
| dictTLS 数据／代码 | `third_party/zju-connect/third_party/utls/dicttls` | [`LICENSE`](../third_party/zju-connect/third_party/utls/dicttls/LICENSE)，BSD 3-Clause |

本仓库对内核的固定提交要求及构建门禁见 [`docs/DEVELOPMENT.md`](DEVELOPMENT.md) 和 [`AGENTS.md`](../AGENTS.md)。aTrust 协议实现在本分支尚未完成实机回归，具体状态见主 README 与 [`roadmap.md`](roadmap.md)。

## Go 依赖

桌面模块、内核模块及 Android 原生组件的依赖声明分别在：

- [`go.mod`](../go.mod) / `go.sum`；
- [`third_party/zju-connect/go.mod`](../third_party/zju-connect/go.mod) / 子模块的 `go.sum`；
- [`packaging/build-inputs.json`](../packaging/build-inputs.json) 中的构建输入锁。

主要直接依赖包括 MyGo、sing-tun、sing、gVisor、uTLS、OPAQUE 及其他 Go 模块；每个模块的许可证保存在其源码目录的 `LICENSE`／`LICENSE.*` 文件中。打包脚本会把一组固定模块的许可证复制到发行包的 `LICENSES/` 目录（见 `scripts/package-windows.sh`、`scripts/package-linux.sh`、`scripts/package-mac.sh` 和 `packaging/desktop-license/README.md`）。**新增或升级依赖时，请重新检查传递依赖及其许可证，不要把本文或现有 `LICENSES/` 当作完整清单。**

## Windows 组件

| 组件 | 位置 | 说明 |
|---|---|---|
| Wintun 预编译二进制 | `packaging/windows/Wintun-LICENSE.txt` | WireGuard LLC 的预编译二进制许可；使用和再分发须遵守文件中的限制，不能把它当作 AGPL 或普通宽松许可证 |
| Wintun 驱动／接口引用 | 构建产物及运行时系统组件 | 版本由构建输入和随包文件确定；实际二进制分发前请核对相应许可文本 |

## Android 与桌面运行时依赖

- Android Gradle 构建使用 `android/app/build.gradle.kts` 和 `packaging/build-inputs.json` 锁定的 AGP、Kotlin、Compose、AndroidX、JDK 与 SDK 组件；Java/Kotlin 依赖的许可证请从对应 artifact 的元数据和源码归档核对。仓库内不复制每一份 Gradle artifact 的许可证。
- 桌面端使用 MyGo GUI、系统 WebView／浏览器、系统凭据库、操作系统网络组件和平台打包工具（NSIS、Gradle、Xcode/macOS 工具链等）；这些组件的许可证与使用条款分别由其权利方确定。

## 发行包内的许可证

发行包应保留随包 `LICENSES/` 目录、本仓库 `LICENSE` 和相关上游许可证文本；如果发行包修改了上述文件、增加了新的组件或仅分发二进制，请同时核对 AGPL-3.0 的对应源码提供义务及其他许可证的声明要求。本文档不保证任何具体发行包已经满足全部合规义务。

## 名称与归属

EasyConnect、aTrust、Windows、Android、macOS、Linux、Wintun、Go、Kotlin、Compose 等名称属于各自权利人。项目中对这些名称的使用仅用于说明兼容对象、运行平台或依赖关系，不表示其权利方对本项目的官方支持、认证或背书。品牌、商标使用规则应以对应权利人的公开政策为准。
