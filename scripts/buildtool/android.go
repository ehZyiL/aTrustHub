package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Android toolchain and dependency versions share the existing source lock.
// Gradle reads this same object instead of maintaining another version catalog.
type androidInputs struct {
	MinSDK       int    `json:"min_sdk"`
	CompileSDK   int    `json:"compile_sdk"`
	TargetSDK    int    `json:"target_sdk"`
	BuildTools   string `json:"build_tools"`
	JDK          int    `json:"jdk"`
	Gradle       string `json:"gradle"`
	GradleSHA256 string `json:"gradle_sha256"`
	AGP          string `json:"agp"`
	Kotlin       string `json:"kotlin"`
	ComposeBOM   string `json:"compose_bom"`
	Activity     string `json:"activity"`
	Core         string `json:"core"`
	Coroutines   string `json:"coroutines"`
}

func validateProfile(o options) error {
	profile := o.profile
	if profile == "" { // Existing callers and tests use the desktop default.
		profile = "desktop"
	}
	if o.targetOS == "android" {
		if profile != "android-probe" || o.arch != "arm64" {
			return errors.New("Android currently requires -profile android-probe -arch arm64")
		}
		return nil
	}
	if profile != "desktop" {
		return fmt.Errorf("profile %q requires -os android", profile)
	}
	return nil
}

func validateAndroidInputs(lock *androidInputs) error {
	if lock == nil || lock.MinSDK != 29 || lock.CompileSDK < lock.TargetSDK || lock.TargetSDK < lock.MinSDK ||
		lock.JDK != 17 || lock.BuildTools == "" || lock.Gradle == "" || len(lock.GradleSHA256) != 64 ||
		lock.AGP == "" || lock.Kotlin == "" || lock.ComposeBOM == "" || lock.Activity == "" || lock.Core == "" || lock.Coroutines == "" {
		return errors.New("Android build inputs must pin SDK, JDK, Gradle/checksum and application dependencies")
	}
	checksum, err := hex.DecodeString(lock.GradleSHA256)
	if err != nil || len(checksum) != 32 {
		return errors.New("Android Gradle checksum must be a SHA-256 hex digest")
	}
	return nil
}

func buildAndroidProbe(o options, goTool string, m *manifest) error {
	// An APK native-library directory is the only execution location used by
	// the probe. These files are PIE executables, not JNI libraries.
	targets := []struct{ dir, pkg, name string }{
		{o.root, "./cmd/android-probe", "jniLibs/arm64-v8a/libandroid_probe.so"},
		{o.worker, "./cmd/connect-hub-worker", "jniLibs/arm64-v8a/libconnect_hub_worker.so"},
	}
	flags := []string{"-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=-s -w"}
	m.BuildFlags = append(append([]string(nil), flags...), "CGO_ENABLED=0")
	m.ComponentFlags = make(map[string][]string)
	for _, target := range targets {
		path := filepath.Join(o.out, filepath.FromSlash(target.name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		args := append([]string{"build"}, flags...)
		args = append(args, "-o", path, target.pkg)
		if err := execute(target.dir, buildEnv(map[string]string{"GOOS": "android", "GOARCH": "arm64"}), goTool, args...); err != nil {
			return err
		}
		binary, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		m.Components = append(m.Components, target.name)
		m.ComponentFlags[target.name] = append(append([]string(nil), flags...), "CGO_ENABLED=0")
		m.SHA256[target.name] = digest(binary)
	}
	return nil
}
