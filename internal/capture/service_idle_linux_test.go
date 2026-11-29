package capture

import (
	"os"
	"testing"
	"time"
)

func TestSystemdListenerFD(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}
	cases := []struct {
		name string
		env  map[string]string
		pid  int
		want uintptr
		ok   bool
	}{
		{name: "activated", env: map[string]string{"LISTEN_PID": "4242", "LISTEN_FDS": "1"}, pid: 4242, want: 3, ok: true},
		{name: "not activated", env: map[string]string{}, pid: 4242},
		{name: "foreign pid", env: map[string]string{"LISTEN_PID": "1", "LISTEN_FDS": "1"}, pid: 4242},
		{name: "ambiguous descriptors", env: map[string]string{"LISTEN_PID": "4242", "LISTEN_FDS": "2"}, pid: 4242},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fd, ok := systemdListenerFD(env(tc.env), tc.pid)
			if ok != tc.ok || fd != tc.want {
				t.Fatalf("systemdListenerFD() = (%d, %t), want (%d, %t)", fd, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestIdleExitTimeout(t *testing.T) {
	activated := func(key string) string {
		switch key {
		case "LISTEN_PID":
			return "7"
		case "LISTEN_FDS":
			return "1"
		}
		return ""
	}
	foreground := func(string) string { return "" }
	cases := []struct {
		name  string
		value string
		set   bool
		env   func(string) string
		want  time.Duration
	}{
		{name: "socket activated", env: activated, want: defaultIdleExit},
		{name: "foreground stays resident", env: foreground},
		{name: "explicit window", value: "2m", set: true, env: foreground, want: 2 * time.Minute},
		{name: "explicit window for activation", value: "90s", set: true, env: activated, want: 90 * time.Second},
		{name: "disabled by override", value: "0", set: true, env: activated},
		{name: "invalid override is ignored", value: "soon", set: true, env: activated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// t.Setenv cannot unset a variable, and the override applies only
			// when it is present, so the default cases remove it explicitly.
			previous, had := os.LookupEnv(idleExitEnv)
			if err := os.Unsetenv(idleExitEnv); err != nil {
				t.Fatalf("Unsetenv(%s): %v", idleExitEnv, err)
			}
			t.Cleanup(func() {
				if had {
					os.Setenv(idleExitEnv, previous)
					return
				}
				os.Unsetenv(idleExitEnv)
			})
			if tc.set {
				t.Setenv(idleExitEnv, tc.value)
			}
			if got := idleExitTimeout(tc.env, 7); got != tc.want {
				t.Fatalf("idleExitTimeout() = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestServiceIdle(t *testing.T) {
	s := &Service{sessions: map[string]*capturedSession{}, aliases: map[string]*sharedAliases{}}
	if !s.idle() {
		t.Fatal("a helper without leases must report idle")
	}
	s.sessions["app"] = &capturedSession{}
	if s.idle() {
		t.Fatal("an attached capture session must keep the helper running")
	}
	delete(s.sessions, "app")
	s.aliases["app"] = &sharedAliases{}
	if s.idle() {
		t.Fatal("a shared alias set must keep the helper running")
	}
	delete(s.aliases, "app")
	s.system = &systemRuntime{}
	if s.idle() {
		t.Fatal("the system runtime must keep the helper running")
	}
	s.system = nil
	if !s.idle() {
		t.Fatal("the helper must report idle once every lease is gone")
	}
}
