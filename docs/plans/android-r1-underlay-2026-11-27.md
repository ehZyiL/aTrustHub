# R1 Android 上行注入实施记录

日期：2026-11-27。对应 [详细方案 W02/W03](android-core-implementation-2026-11-27.md)。状态：**代码接线与编译完成，回归/真机测试后置，G1 尚未通过**。

## 关联文件与实现

- [contract/underlay.go](../../internal/vpn/contract/underlay.go)、[vpn/underlay.go](../../internal/vpn/underlay.go)：会话拥有的 UnderlayFactory；桌面保留默认适配，Android 缺少显式策略时失败。
- [vpn/zju.go](../../internal/vpn/zju.go)、[zju_login.go](../../internal/vpn/zju_login.go)：aTrust session、自动/外部登录的认证发现、取消及认证方式探测统一采用注入上行，不再只取消等待而留下独立发现 goroutine。
- [vpn/manager.go](../../internal/vpn/manager.go)：NewManagerWithOptions 固定平台依赖，保存会话探测经同一工厂。旧 NewManager 仍可调用。
- [vpn/easyconnect.go](../../internal/vpn/easyconnect.go)、[certificate.go](../../internal/vpn/certificate.go)：显式 WorkerOptions 支持绝对路径和网络参数；Android 不查桌面目录/环境覆盖；证书探测也使用相同参数。
- [androidcore/underlay.go](../../internal/androidcore/underlay.go)：不可变 UID 排除确认、物理 DNS、network epoch；Android 服务装配尚待 A1b。
- [内核 PATCHES](../../third_party/zju-connect/PATCHES.md)：aTrust context 公共入口、Worker RunWithOptions、UIDExcluded 上行、公共解析器和证书探测注入。
- [build-inputs](../../packaging/build-inputs.json)：与 gitlink 一起固定新内核 `bd7289dbc7bfbc30b60de7fa041fb37923791a6f`，内核本地分支 `feature/android-underlay`。

沿用现有工厂/显式装配模式；Worker 控制协议保持 v7，未修改生成消息。网络参数是非秘密 IP/epoch；密码、验证码和 cookie 不进入 argv。UID 排除由宿主确认，不等于本阶段已经证明所有目标 ROM 的子进程绕过策略。

## 构建与尚未验证

已通过官方 Go 1.27.4 编译：Linux 的 vpn/contract/androidcore；内核 aTrust/desktop/underlay/resolve/Worker；Android arm64 的 vpn/androidcore 与实际 Worker 入口。取消掉的错误构建已修正，记录以最终结果为准。

按用户要求，本轮没有执行 Go/Kotlin 回归或真实网关测试。后续需补全工厂调用覆盖、HTTP 取消、DNS 不回环、证书探测、Worker EOF/父死亡、Windows/Linux 默认行为与实网验收。仅 Linux/Android 编译成功不能将这些门禁勾为通过。

内核提交和产品提交当前均在本地，未推送远端。分发/干净远端检出前，需确保 fork 中该内核提交可取得；当前本地子模块构建可以使用固定对象。

回退时将内核提交/gitlink/build-inputs 与产品调用一起回退，不单独降低 Worker 或修改 IPC 版本。桌面旧构造入口保留，尚未执行会话文件格式迁移。
