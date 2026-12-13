#!/usr/bin/env python3
"""Locked Android builds and device tests that never uninstall the user's app."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time
import zipfile

ROOT = Path(__file__).resolve().parent.parent
PACKAGE = "io.github.ehzyil.connecthub"
LIBRARIES = ("libandroid_probe.so", "libapp_core.so", "libconnect_hub_worker.so")
DEFAULT_CLASSES = ",".join(f"{PACKAGE}.{name}" for name in (
    "core.AndroidBoundaryTest", "ui.AuthenticationUiTest", "ui.ConnectionFlowUiTest"))

# 依赖仓库的限流（Maven Central 返回 429）与连接抖动是上游瞬时故障，重试即可；
# 编译、lint、测试等真实失败不匹配这些特征，第一次就停下。
TRANSIENT_GRADLE_FAILURE = re.compile(
    r"status code (?:429|500|502|503|504)\b"
    r"|Read timed out|Connection (?:reset|refused|timed out)"
    r"|Connect to .* failed"
    r"|Temporary failure in name resolution",
    re.IGNORECASE)
GRADLE_ATTEMPTS = 3
GRADLE_RETRY_DELAY = 15.0


def run(arguments, *, capture=False, env=None, stdout=None):
    result = subprocess.run([str(arg) for arg in arguments], cwd=ROOT, env=env,
                            stdout=stdout if stdout else subprocess.PIPE if capture else None,
                            stderr=subprocess.PIPE if capture else None, check=False)
    if result.returncode:
        # Do not dump arbitrary device output or signing environment on failure.
        raise RuntimeError(f"{Path(str(arguments[0])).name} failed (exit {result.returncode})")
    return result.stdout.decode("utf-8", errors="replace") if capture else ""


def digest(data):
    return hashlib.sha256(data).hexdigest()


def verify_apk(apk, lock_file, receipt_file):
    if not apk.is_file() or apk.stat().st_size > 512 * 1024 * 1024:
        raise RuntimeError("APK missing or exceeds size limit")
    receipt = json.loads(receipt_file.read_text(encoding="utf-8"))
    if receipt.get("apk_sha256") != digest(apk.read_bytes()):
        raise RuntimeError("APK does not match its receipt")
    with zipfile.ZipFile(apk) as archive:
        names = archive.namelist()

        def read(name, maximum):
            if names.count(name) != 1 or archive.getinfo(name).file_size not in range(1, maximum + 1):
                raise RuntimeError(f"APK component missing, duplicated or oversized: {name}")
            return archive.read(name)

        manifest_data = read("assets/build-manifest.json", 65536)
        manifest = json.loads(manifest_data)
        if manifest.get("schema") != 2 or manifest.get("target") != "android/arm64":
            raise RuntimeError("Incompatible native receipt in APK")
        if manifest.get("inputs_sha256") != digest(lock_file.read_bytes()):
            raise RuntimeError("APK uses different build inputs")
        if receipt.get("native_receipt_sha256") != digest(manifest_data):
            raise RuntimeError("APK contains a different native receipt")
        for library in LIBRARIES:
            data = read(f"lib/arm64-v8a/{library}", 128 * 1024 * 1024)
            if manifest.get("sha256", {}).get(f"jniLibs/arm64-v8a/{library}") != digest(data):
                raise RuntimeError(f"APK native checksum mismatch: {library}")


def clean(root, all_outputs=False):
    relative = ["android/app/build/intermediates", "android/app/build/tmp",
                "android/app/build/kotlin", "android/app/build/generated",
                "android/.gradle", "android/.kotlin"]
    if all_outputs:
        relative = ["android/app/build", "android/.gradle", "android/.kotlin", "build/android/core"]
    root = root.resolve()
    for name in relative:
        target = root / name
        if not target.exists() and not target.is_symlink():
            continue
        if target.is_symlink() or not target.resolve().is_relative_to(root):
            raise RuntimeError(f"Refusing to clean a path outside the repository: {name}")
        shutil.rmtree(target)
        print(f"Removed {name}")


def environment(lock):
    env = dict(os.environ, GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="-mod=readonly", GOOS="", GOARCH="")
    go = env.get("GO", "go")
    version = run([go, "env", "GOVERSION"], capture=True, env=env).strip()
    if version != "go" + lock["go"]:
        raise RuntimeError(f"Go {lock['go']} required; found {version}. Set GO to the locked compiler.")
    env["GO"] = shutil.which(go) or str(Path(go).resolve())
    java = Path(env["JAVA_HOME"]) / "bin" / ("java.exe" if os.name == "nt" else "java") if env.get("JAVA_HOME") else Path(shutil.which("java") or "java")
    result = subprocess.run([str(java), "-XshowSettings:properties", "-version"], capture_output=True, text=True, check=True)
    if not re.search(rf"java\.specification\.version\s*=\s*{lock['android']['jdk']}\s*$", result.stderr, re.M):
        raise RuntimeError(f"JDK {lock['android']['jdk']} required; set JAVA_HOME")
    sdk_value = env.get("ANDROID_HOME") or env.get("ANDROID_SDK_ROOT")
    if not sdk_value:
        raise RuntimeError("Set ANDROID_HOME to the Android SDK directory")
    sdk = Path(sdk_value).resolve()
    for component in (f"platforms/android-{lock['android']['compile_sdk']}/android.jar",
                      f"build-tools/{lock['android']['build_tools']}/lib/apksigner.jar"):
        if not (sdk / component).is_file():
            raise RuntimeError(f"Missing locked SDK component: {component}")
    env["ANDROID_HOME"] = env["ANDROID_SDK_ROOT"] = str(sdk)
    worker = ROOT / "third_party/zju-connect"
    if run(["git", "-C", worker, "rev-parse", "HEAD"], capture=True).strip() != lock["kernel_commit"]:
        raise RuntimeError("Initialize the locked kernel: git submodule update --init --recursive")
    return env


def stream(arguments, env):
    """Run a command, echoing merged output live, and return (exit code, output)."""
    process = subprocess.Popen([str(arg) for arg in arguments], cwd=ROOT, env=env,
                               stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                               text=True, encoding="utf-8", errors="replace", bufsize=1)
    lines = []
    with process.stdout:
        for line in process.stdout:
            sys.stdout.write(line)
            lines.append(line)
    sys.stdout.flush()
    return process.wait(), "".join(lines)


def gradle(tasks, args, env, attempts=GRADLE_ATTEMPTS, sleep=time.sleep):
    wrapper = ROOT / "android" / ("gradlew.bat" if os.name == "nt" else "gradlew")
    # --build-cache 让 lint/compile 这类重复任务在 CI 上直接复用上次输出；
    # --parallel 对单模块 app 影响很小，但配缓存一起开没有副作用。
    command = [wrapper, "-p", ROOT / "android", *tasks, "--no-daemon", "--console=plain",
               "--build-cache", "--parallel"]
    if args.development:
        command.append("-PdevelopmentNative=true")
    status, output = 0, ""
    for attempt in range(1, attempts + 1):
        status, output = stream(command, env)
        if not status:
            return
        if attempt == attempts or not TRANSIENT_GRADLE_FAILURE.search(output):
            break
        delay = GRADLE_RETRY_DELAY * 2 ** (attempt - 1)
        print(f"Android: 依赖下载遇到上游瞬时故障，{delay:.0f}s 后重试 (第 {attempt}/{attempts} 次)",
              file=sys.stderr, flush=True)
        sleep(delay)
    raise RuntimeError(f"gradlew failed (exit {status})")


def artifacts(variant):
    output = ROOT / "android/app/build/outputs/apk" / variant
    receipt = ROOT / "build/android/core" / ("apk-receipt.json" if variant == "debug" else "apk-release-receipt.json")
    name = json.loads(receipt.read_text(encoding="utf-8")).get("apk")
    allowed = ("app-debug.apk",) if variant == "debug" else ("app-release.apk", "app-release-unsigned.apk")
    if name not in allowed:
        raise RuntimeError("Invalid APK name in receipt")
    return output / name, receipt


def device(args, env):
    adb = str(Path(env["ANDROID_HOME"]) / "platform-tools" / ("adb.exe" if os.name == "nt" else "adb"))
    if args.serial:
        if not re.fullmatch(r"[A-Za-z0-9._:-]+", args.serial):
            raise RuntimeError("Invalid ADB serial")
        command = [adb, "-s", args.serial]
    else:
        rows = run([adb, "devices"], capture=True).splitlines()[1:]
        devices = [row.split()[0] for row in rows if len(row.split()) >= 2 and row.split()[1] == "device"]
        if len(devices) != 1:
            raise RuntimeError("Exactly one authorized device required; otherwise use --serial")
        command = [adb, "-s", devices[0]]
    if run([*command, "get-state"], capture=True).strip() != "device":
        raise RuntimeError("ADB device is not ready")
    return command


def backup(command):
    installed = run([*command, "shell", "pm", "list", "packages", PACKAGE], capture=True).splitlines()
    if f"package:{PACKAGE}" not in installed:
        return
    # Back up outside the repository; never print private data. run-as fails
    # closed for a non-debuggable installation. Keystore keys are not exported.
    folder = Path(tempfile.mkdtemp(prefix="connect-hub-device-backup-"))
    folder.chmod(0o700)
    target = folder / "private-data.tar"
    try:
        with target.open("xb") as output:
            target.chmod(0o600)
            # Shell v2 propagates the run-as/tar exit status. exec-out does not.
            run([*command, "shell", "-T", "run-as", PACKAGE, "tar", "-cf", "-", "."], stdout=output)
        validate_backup(target)
    except Exception:
        target.unlink(missing_ok=True)
        folder.rmdir()
        raise
    print(f"Private backup (keep locally): {target}", flush=True)


def validate_backup(target):
    if target.stat().st_size not in range(1024, 512 * 1024 * 1024 + 1):
        raise RuntimeError("Private backup is empty or exceeds size limit")
    try:
        count = 0
        total = 0
        with tarfile.open(target, mode="r:") as archive:
            for entry in archive:
                count += 1
                if entry.isfile():
                    total += entry.size
                    if total > 512 * 1024 * 1024:
                        raise RuntimeError("Private backup exceeds size limit")
                    with archive.extractfile(entry) as source:
                        remaining = entry.size
                        while remaining:
                            chunk = source.read(min(remaining, 65536))
                            if not chunk:
                                raise RuntimeError("Private backup is truncated")
                            remaining -= len(chunk)
        if not count:
            raise RuntimeError("Private backup contains no entries")
    except (tarfile.TarError, EOFError) as error:
        raise RuntimeError("Private backup is unreadable or truncated") from error


def require_idle(command):
    services = run([*command, "shell", "dumpsys", "activity", "services", PACKAGE], capture=True)
    if ".vpn.HubVpnService" in services:
        raise RuntimeError("An existing Hub VPN service is running; stop the connection before device tests")


def instrument(command, classes, allow_skips=False, platform_vpn=False):
    if not re.fullmatch(r"[A-Za-z0-9_.$#,]+", classes):
        raise RuntimeError("Invalid instrumentation class selector")
    require_idle(command)
    arguments = [*command, "shell", "am", "instrument", "-w", "-r", "-e", "class", classes]
    if platform_vpn:
        arguments.extend(("-e", "platformVPN", "true"))
    output = run([*arguments, f"{PACKAGE}.test/androidx.test.runner.AndroidJUnitRunner"], capture=True)
    print(output)
    summary = re.search(r"OK \((\d+) tests?\)", output)
    if not summary or int(summary[1]) == 0 or any(marker in output for marker in (
            "FAILURES!!!", "INSTRUMENTATION_FAILED", "shortMsg=")):
        raise RuntimeError("Device tests did not finish successfully; see instrumentation output")
    statuses = [int(code) for code in re.findall(r"(?m)^INSTRUMENTATION_STATUS_CODE: (-?\d+)\s*$", output)]
    skipped = sum(code in (-3, -4) for code in statuses)
    passed = statuses.count(0)
    print(f"Device tests: {passed} passed, {skipped} skipped")
    if passed == 0 or any(code not in (0, 1, 2, -3, -4) for code in statuses):
        raise RuntimeError("Device tests had no passing cases or reported a failure")
    if skipped and not allow_skips:
        raise RuntimeError("Device validation incomplete: skipped cases; unlock/prepare the device and retry")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("check", "build", "test", "verify", "install", "device-test", "clean"))
    parser.add_argument("--variant", choices=("debug", "release", "all"), default="debug")
    parser.add_argument("--development", action="store_true", help="record uncommitted sources in the native receipt")
    parser.add_argument("--serial")
    parser.add_argument("--class", dest="classes", default=DEFAULT_CLASSES)
    parser.add_argument("--allow-skips", action="store_true", help="report skips without failing; zero passing cases still fails")
    parser.add_argument("--platform-vpn", action="store_true", help="enable the explicit test VPN; requires an unlocked device and system consent")
    parser.add_argument("--all", action="store_true", help="clean also removes APKs, reports and native output")
    args = parser.parse_args()
    if args.all and args.action != "clean":
        parser.error("--all only applies to clean; use --variant all to build both variants")
    if args.action == "clean":
        clean(ROOT, args.all)
        return
    if args.action in ("install", "device-test") and args.variant != "debug":
        parser.error("install/device-test require --variant debug")
    lock_file = ROOT / "packaging/build-inputs.json"
    lock = json.loads(lock_file.read_text(encoding="utf-8"))
    variants = ("debug", "release") if args.variant == "all" else (args.variant,)
    if args.action != "verify":
        env = environment(lock)
        if args.action == "check":
            print("Locked Go, JDK, SDK and kernel are available")
            return
        command = device(args, env) if args.action in ("install", "device-test") else None
        if args.action == "device-test":
            require_idle(command)
            backup(command)
        tasks = [":app:probeReceipt" if value == "debug" else ":app:releaseReceipt" for value in variants]
        if args.action in ("test", "device-test"):
            tasks.append(":app:testDebugUnitTest")
            # instrumentation 源码必须能编译；只有真要上真机时才打包那个 APK，
            # 发布流水线从不跑 instrumentation，别为它付打包成本。
            tasks.append(":app:compileDebugAndroidTestKotlin")
            if args.action == "device-test":
                tasks.append(":app:assembleDebugAndroidTest")
            # debug 与 release 是两个构建类型，lint 命中面不同，两个都跑。
            tasks.extend(f":app:lint{value.title()}" for value in variants)
        gradle(tasks, args, env)
    for variant in variants:
        apk, receipt = artifacts(variant)
        verify_apk(apk, lock_file, receipt)
        print(f"Verified {apk.relative_to(ROOT)}", flush=True)
    if args.action in ("install", "device-test"):
        if args.action == "device-test":
            require_idle(command)
        run([*command, "install", "-r", "-t", artifacts("debug")[0]])
        if args.action == "device-test":
            run([*command, "install", "-r", "-t", ROOT / "android/app/build/outputs/apk/androidTest/debug/app-debug-androidTest.apk"])
            instrument(command, args.classes, args.allow_skips, args.platform_vpn)


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, OSError, ValueError, zipfile.BadZipFile, subprocess.SubprocessError) as error:
        print(f"Android: {error}", file=sys.stderr)
        sys.exit(1)
