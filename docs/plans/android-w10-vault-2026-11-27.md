# W10：设备密钥与作用域密文保存

日期 2026-11-27，分支 `feature/android-support`。实现阶段检查限于构建、打包和静态分析；自动化回归、安装、密钥故障与真实网关测试集中后置，G4 未通过。

## 关联文件

- `android/.../security/SecretVault.kt`：AndroidKeyStore AES-GCM、安装身份、作用域 AAD、AtomicFile 和容量限制。
- `android/.../core/MemoryHost.kt`：内存前端、两种保存策略、宿主 RPC、删除代次和保存失败状态。
- `android/.../core/{CoreController,CoreStatus}.kt`、`ui/CoreDebugScreen.kt`、`MainActivity.kt`：显式保存选择及非秘密错误展示。
- `android/app/src/main/AndroidManifest.xml`、`res/xml/{backup_rules,data_extraction_rules}.xml`：云备份和设备迁移排除。
- 参考现有 `GuardManifest.kt` 的原子文件模式、`CoreWire.kt` 的严格 JSON、`MemoryHost.kt` 的作用域与代次验证；沿用既有 HostStore 有界传输，不改 Worker v7。

## 已接入行为

每个接入点分别选择“保存密码/TOTP”和“保存会话”，默认关闭。未选择时只保留 Service 内存；断开保留，登出清除当前作用域秘密和会话，修改服务器/账号/认证域或删除接入点时清理旧作用域。保存失败保留本次内存数据并展示错误，不能把连接成功显示成已经保存。

密文位于 `noBackupFilesDir/secret-vault`。AndroidKeyStore 保存 256 位 AES 密钥，AES/GCM/NoPadding 使用每次新生成的 12 字节 IV 和 128 位认证标签。记录包络为版本、IV、密文与标签；AAD 包括 schema/用途、随机安装身份和带长度的完整 SessionKey。密码、TOTP、认证会话和资源分别保存；Go 只经私有有界 IPC 获得必要明文，不接触密钥或文件路径。

秘密最多 16 KiB、每项会话最多 2 MiB、全部密文预算 32 MiB、最多 64 个保存策略。策略 JSON 严格校验字段、类型、重复键和大小。原子写后读回比较，密文再解密比对；检查 `.bak`/`.new` 残留，不把恢复副本误判为全新安装。缺失密钥且有密文、坏标签、锁定和存储错误分别返回稳定错误码，不自动删旧文件或重新生成密钥覆盖已有记录。

删除先使内存传输代次失效，随后清理持久记录；删除失败可见，不能声称跨多个文件的原子删除。配置权威重新读取时 reconcile 清除不再存在的作用域，覆盖配置已保存但宿主未更新即崩溃的情况。保护清单独立保留，只用于阻断。

未实现旧桌面秘密/会话明文导入；配置仍由核心 schema 校验。若后续增加导入，需要来源校验、密文写回验证和用户明确处理原副本，不能静默复用桌面路径。

## 验证与限制

- `:app:probeReceipt :app:lintDebug -PdevelopmentNative=true` 成功，包含实际核心依赖审计、原生产物、来源收据及 debug APK；lint 为 0 error、4 warning（固定依赖更新建议、arm64-only 与应用图标）。收据明确记录开发脏树；回归与设备测试未执行。
- 备份设为禁用，并分别提供旧版 full-backup 和 Android 12+ cloud/device-transfer 排除；数据本身也位于 noBackup。实际 OEM 迁移和安装后明文扫描待验。
- 读取前检查 UserManager 解锁状态和 Keyguard 锁屏状态。密钥未要求逐次生物认证，也未启用 `unlockedDeviceRequired`；这些应用层检查不能描述成硬件强制锁屏策略。不声明 StrongBox 或所有设备均为硬件密钥。
- JVM/Go 字符串副本无法保证立即擦除；只对可控 ByteArray 尽早清零，不把它描述成完整内存保密保证。
- 密钥失效、坏文件、磁盘耗尽、锁屏竞态、注销后晚到写、应用数据清除/重装和备份迁移仍需集中测试。下一工作包 W11 接入恢复等待和预算。

回退只停用保存功能或退回此前调试 APK；不转为明文。升级签名、格式兼容和设备实际行为尚无验收证据。
