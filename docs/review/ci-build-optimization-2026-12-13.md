# CI 构建优化记录（2026-12-13）

对象：`.github/workflows/build.yml`（发布流水线）与 `android-core.yml`（PR 门禁）。
目标不是"墙钟好看"，而是**单次发布消耗的 runner 配额**——因为配额是有限资源，
墙上快 30 秒但多用一个 10 倍速率的槽位，等于白忙。

## 一、先算清账：配额大头不是最慢的 job

GitHub 计费倍率：Linux 1×、Windows 2×、macOS 10×。把 v0.3.6 那次 run（403s 墙钟）
按倍率换算：

| job | 墙钟 | 倍率 | 席位分钟 | 占比 |
|---|---|---|---|---|
| macOS arm64 + amd64 | 227s | 10× | 37.8 | **68%** |
| Windows | 313s | 2× | 10.4 | 19% |
| Android | 348s | 1× | 5.8 | 10% |
| Linux | 62s | 1× | 1.0 | 2% |
| 发布 | 50s | 1× | 0.8 | 1% |
| **合计** | 403s | | **55.8** | |

结论：**先动 macOS**。Android 墙钟最长但只值 5.8 分钟；macOS 墙钟排在第三却占三分之二。
任何"按墙钟排序"的优化都会做错方向。

## 二、方法：先测量，再改，改完必须跑第二次

三条硬规矩，都是踩出来的：

1. **判断效果至少跑两次。** `actions/cache` 第一次跑是冷的，比优化前还慢（83 vs 56 分钟）。
   只看第一次会得出"优化无效"的错误结论。
2. **只信 step 级数据。** GitHub 的 `--json jobs` 不带起止时间，要用 REST
   `/runs/{id}/jobs` 拿每个 step 的 `started_at`/`completed_at`；包级耗时则要从 job 日志里
   抓 `ok  <pkg>  <Ns>` 行（Gradle 的 task 时间戳是批量写的，抓不到，见第五节）。
3. **改配置类的东西要 A/B。** 例如 `lintRelease` 的实际成本，是临时把它从任务列表摘掉跑
   一次、再还原，得到 14–18s 的真实值，而不是按直觉估 35–40s。

## 三、落地的东西

| 改动 | 依据 | 效果 |
|---|---|---|
| GOCACHE 缓存（四个 job） | setup-go 只缓存模块，不缓存编译产物；本地实测 darwin/arm64 冷 12.6s、热 0.95s | macOS 打包 255s→35s，Windows 测试 145s→55s，Linux 测试 112s→29s |
| macOS 两架构合并成一个 job | 同一台 Intel runner 交叉编译，拆两个 job 只是多付一次 setup + 检出、多占一个 10× 槽位 | 37.8 → 16.5 分钟 |
| Gradle `--build-cache --parallel` + 缓存 `build-cache-1` | 之前命令没有缓存开关，缓存路径也没进 `actions/cache`，等于每次重算 task 输出 | Android「构建并校验 APK」320s → 157–177s |
| instrumentation APK 只在 device-test 打包 | 发布流水线从不跑 instrumentation，`assembleDebugAndroidTest` 纯属打包成本；源码仍由 `compileDebugAndroidTestKotlin` 编译把关 | 同上 |
| `concurrency` + `timeout-minutes` | 默认 360 分钟，任何一步挂死就是烧满 6 小时；同分支连推会两个 run 抢同一份 cache 写权限 | 挂死熔断 25–30 分钟 |
| 交叉编译检查（Linux job） | 本地 `go build ./...` 看不到 `GOOS` 差异 | 见第四节 |

汇总：**403s / 55.8 分钟 → 206s / 27.5 分钟**（−49% 墙钟，−51% 配额）。

## 四、被数据否掉的三件事

**① Windows 测试缩到平台专属（省 30s）—— 实测省 0 秒。**
把热缓存那次 Windows job 的日志按包拆开：

```
internal/desktop   44.0s   ← 抓过真 bug，必须留
tests/e2e          30.6s   ← 有 runtime.GOOS=="windows" 分支
scripts/buildtool   0.8s
内核 22 个包合计      0.0s   ← 全部 cached
```

"内核占大头"在热缓存下不成立。能砍的只有 `desktop` 与 `e2e`，两个都带 Windows 语义，
砍掉是拿覆盖率换时间。

**② 砍 `lintRelease`（省 30–40s）—— 实测只有 14–18s。**
去掉后「构建并校验 APK」从 173s 降到 159s。1× 倍率下约 0.25 分钟配额（0.9%）。
`lintDebug` 与 `lintRelease` 是两个构建类型（`BuildConfig.DEBUG`、minify 不同），
不值得为这点时间收窄 release 侧检查。

**③ NSIS 降压缩（28s→18s）—— 方向反了。**
省的是 0.3 分钟 CI 配额，代价是用户下载的安装包大几 MB。用户的带宽比我们的 runner 分钟贵。

## 五、两次真实踩坑

**坑一：`internal/capture` 全是 `_linux` 文件，被跨平台代码引用。**
把 `capture.ErrHelperLicenseMismatch` 用进了 `internal/desktop/auto_capture.go` 之后，
Windows 与 macOS 两个 job 一起挂在打包步：

```
imports github.com/ehzyil/connect-hub/internal/capture: build constraints exclude all Go files
```

修法是给 capture 加一个无构建约束的 `errors.go`；同时**在 Linux job 加了一步
`GOOS=windows/darwin go build`**（约 55s，1× 倍率），这类问题以后在最快的 job 里就拦下来，
不用等两个平台各挂一次。Linux job 不在关键路径上，这 55s 买得值。

**坑二：合并 macOS 后 `hdiutil create failed - Resource busy`。**
同一个 runner 上连续打两个架构的 DMG，前一个镜像的设备没释放。给 `package-mac.sh` 的
`hdiutil create` 加了 3 次重试。这类"合并后暴露"的抖动，只能靠真实第二次跑发现。

**坑三（流程）：0s failure + `jobs: []`。**
`gh run view --json jobs` 返回空数组 = GitHub 根本没创建 job，是 workflow 表达式解析失败
（当时把 `${{ runner.temp }}` 写成了 `${{{ runner.temp }}}`）。这种情况 `--log-failed`
只会说 log not found，别去翻构建日志。**改完 workflow 必须实际 dispatch 一次**——
PyYAML 能过不代表 GitHub 能解析。

## 六、还没吃到的最大一块：发布走 tag 是冷的

`actions/cache` 的缓存按 ref 作用域：分支与标签互相看不见，标签只能回落到默认分支。
所以 `git push origin v0.3.7` 触发的第一次构建必然是冷的（56–83 分钟），
只有同一个 tag 重跑才热（命中它自己上一次存下的条目——v0.3.6 那次就是重跑，前一次已经
存好了分支外的 tag 条目）。

办法：**发版走分支上的 `workflow_dispatch`**（`-f create_release=true -f custom_tag=vX.Y.Z`），
走分支作用域的热缓存。`target_commitish: ${{ github.sha }}` 保证标签落在实际构建的提交上，
tag 与 `app.go` 版本一致性由 workflow 里那一步硬拦。流程写进
[DEVELOPMENT.md §8.5.2](../DEVELOPMENT.md)。

## 七、缓存卫生

仓库缓存上限 10GB，顶满后按 LRU 淘汰。清理前实测 **10.29GB / 23 条**，其中 v0.3.3–v0.3.6
各一套 setup-go + gradle 条目（每个 tag 作用域独立、永远不会被别的 tag 命中）。

清理方式：`scripts/prune-ci-caches.sh`（默认预览），清理后 **4.24GB / 10 条**。
发版改走 dispatch 后不再新增 tag 作用域，条目增长会自然放缓。

## 八、复核方法

```sh
# 单次 run 的 job/step 明细（不接受 --json jobs，它没有时间戳）
gh api "repos/ehZyiL/aTrustHub/actions/runs/<run-id>/jobs" --paginate \
  | python3 -c 'import json,sys,datetime
d=json.load(sys.stdin); t=lambda s: datetime.datetime.fromisoformat(s.replace("Z","+00:00"))
for j in d["jobs"]:
    if j.get("started_at"):
        print(j["name"], int((t(j["completed_at"])-t(j["started_at"])).total_seconds()), "s")'

# 缓存占用与作用域
bash scripts/prune-ci-caches.sh

# 包级耗时（在 job 日志里）
gh run view <run-id> --log | grep -E '^\S+\s+[^\t]+\t.*ok\s+github' | tail -40
```
