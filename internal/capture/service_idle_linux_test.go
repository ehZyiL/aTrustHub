package capture

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSystemdListenerFD(t *testing.T) {
	env := func(values map[string]string) func(string) (string, bool) {
		return func(key string) (string, bool) {
			value, ok := values[key]
			return value, ok
		}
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
	activated := func(key string) (string, bool) {
		switch key {
		case "LISTEN_PID":
			return "7", true
		case "LISTEN_FDS":
			return "1", true
		}
		return "", false
	}
	foreground := func(string) (string, bool) { return "", false }
	cases := []struct {
		name  string
		value string
		set   bool
		env   func(string) (string, bool)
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
			// The real environment carries the override, the fixture carries the
			// activation variables, so both seams are exercised the way Serve
			// wires them.
			lookup := func(key string) (string, bool) {
				if value, ok := os.LookupEnv(key); ok {
					return value, true
				}
				return tc.env(key)
			}
			if got := idleExitTimeout(lookup, 7); got != tc.want {
				t.Fatalf("idleExitTimeout() = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestServiceHasNoLeases(t *testing.T) {
	s := &Service{sessions: map[string]*capturedSession{}, aliases: map[string]*sharedAliases{}}
	if !s.hasNoLeases() {
		t.Fatal("a helper without leases must report no leases")
	}
	s.sessions["app"] = &capturedSession{}
	if s.hasNoLeases() {
		t.Fatal("an attached capture session must keep the helper running")
	}
	delete(s.sessions, "app")
	s.aliases["app"] = &sharedAliases{}
	if s.hasNoLeases() {
		t.Fatal("a shared alias set must keep the helper running")
	}
	delete(s.aliases, "app")
	s.system = &systemRuntime{}
	if s.hasNoLeases() {
		t.Fatal("the system runtime must keep the helper running")
	}
	s.system = nil
	if !s.hasNoLeases() {
		t.Fatal("the helper must report no leases once every lease is gone")
	}
}

// idleTestCommand stands in for nft/ip; the empty journals never reach it.
func idleTestCommand(context.Context, string, string, ...string) ([]byte, error) {
	return nil, nil
}

// waitForListener blocks until Serve created the control socket.
func waitForListener(t *testing.T, s *Service) {
	t.Helper()
	path := filepath.Join(s.dir, "control.sock")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("helper never started listening")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestServeExitsWhenIdle drives the real accept loop with a foreground helper:
// the explicit window makes it expire, and an open lease must hold it up.
func TestServeExitsWhenIdle(t *testing.T) {
	t.Setenv(idleExitEnv, "1s")
	s, err := newService(os.Getuid(), filepath.Join(t.TempDir(), "capture"), idleTestCommand)
	if err != nil {
		t.Fatalf("newService() error = %v", err)
	}
	defer s.Close()
	// The lease exists before Serve starts, so the very first idle check already
	// sees it: the "must stay resident" window cannot race the ticker.
	s.mu.Lock()
	s.sessions["desktop"] = &capturedSession{}
	s.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- s.Serve(context.Background()) }()
	waitForListener(t, s)
	select {
	case err := <-done:
		t.Fatalf("helper exited while a lease was open: %v", err)
	case <-time.After(3 * time.Second):
	}
	s.mu.Lock()
	delete(s.sessions, "desktop")
	s.mu.Unlock()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve() error = %v, want a clean idle exit", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("helper stayed resident without leases")
	}
}
