//go:build linux

package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ahmetozer/sandal/pkg/container/config"
	"github.com/ahmetozer/sandal/pkg/container/config/wrapper"
	"github.com/ahmetozer/sandal/pkg/container/namespace"
	crt "github.com/ahmetozer/sandal/pkg/container/runtime"
	"github.com/ahmetozer/sandal/pkg/controller"
	"github.com/ahmetozer/sandal/pkg/env"
	"golang.org/x/sys/unix"
)

const (
	envUnsavedDaemon = "SANDAL_TEST_UNSAVED_DAEMON" // path of the fake container init
	envUnsavedChild  = "SANDAL_TEST_UNSAVED_CHILD"
)

// TestMain turns this binary into a daemon that runs the real health check
// when envUnsavedDaemon is set. The controller is chosen once per process, so
// each daemon in these tests is a process of its own.
func TestMain(m *testing.M) {
	if bin := os.Getenv(envUnsavedDaemon); bin != "" {
		env.BinLoc = bin
		if _, err := controller.Containers(); err != nil {
			panic(err)
		}
		var wg sync.WaitGroup
		wg.Add(1)
		daemonControlHealthCheck(make(chan bool), &wg)
		return
	}
	if os.Getenv(envUnsavedChild) == "" {
		// Sets and deletes also touch the run dir: not the host's.
		dir, err := os.MkdirTemp("", "sandal-run")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(dir)
		env.RunDir = dir
	}
	m.Run()
}

// isolatedDaemonTest runs the calling test again in new user, mount, net and
// pid namespaces, on a tmpfs of its own. True in the child. Everything the
// child starts ends with it.
func isolatedDaemonTest(t *testing.T) bool {
	t.Helper()
	if os.Getenv(envUnsavedChild) == t.Name() {
		return true
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "SANDAL_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, envUnsavedChild+"="+t.Name(), "SANDAL_LIB_DIR="+dir+"/lib",
		"SANDAL_RUN_DIR="+dir+"/run", "SANDAL_SOCKET="+dir+"/none.sock", "SANDAL_IPV6_MODE=off")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS | syscall.CLONE_NEWNET | syscall.CLONE_NEWPID,
		UidMappings: []syscall.SysProcIDMap{{HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{HostID: os.Getgid(), Size: 1}},
	}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err != nil && !errors.As(err, &exit):
		t.Skipf("needs user namespaces: %v", err)
	case err != nil:
		t.Fatalf("%v\n%s", err, out)
	case bytes.Contains(out, []byte("--- SKIP")):
		t.Skipf("%s", out)
	case !bytes.Contains(out, []byte("--- PASS: "+t.Name())):
		t.Fatalf("the test did not run in its child process:\n%s", out)
	}
	return false
}

// unsavedHost is a host with one startup container, "web", whose recorded pid
// is dead. Its init is a script that notes its pid in starts and stays up.
type unsavedHost struct {
	bin, starts string
	web         *config.Config
}

func newUnsavedHost(t *testing.T) *unsavedHost {
	t.Helper()
	root := filepath.Dir(env.LibDir)
	for _, m := range []struct{ src, dst, typ string }{{"proc", "/proc", "proc"}, {"tmpfs", root, "tmpfs"}} {
		if err := unix.Mount(m.src, m.dst, m.typ, 0, ""); err != nil {
			t.Skipf("mount %s: %v", m.dst, err)
		}
	}
	h := &unsavedHost{bin: filepath.Join(root, "init"), starts: filepath.Join(root, "starts")}
	lower := filepath.Join(root, "lower")
	for _, d := range []string{lower, env.BaseStateDir, env.RunDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// fd 3 is the ready pipe (crt.ReadyFdEnv).
	script := "#!/bin/sh\necho $$ >>" + h.starts + "\nexec 3>&-\nexec sleep 300\n"
	if err := os.WriteFile(h.bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	dead := exec.Command("true")
	if err := dead.Start(); err != nil {
		t.Fatal(err)
	}
	start, _ := crt.ProcessStartTime(dead.Process.Pid)
	dead.Wait()

	host, ns := "host", namespace.Namespaces{}
	for _, n := range []namespace.Name{"cgroup", "ipc", "mnt", "net", "pid", "user", "uts"} {
		ns[n] = namespace.NamespaceConf{UserValue: &host}
	}
	h.web = &config.Config{
		Name: "web", Startup: true, Background: true, Status: crt.ContainerStatusRunning, NS: ns, TmpSize: 1,
		ContPid: dead.Process.Pid, ContPidStart: start,
		HostArgs: []string{"sandal", "run", "--", "x"}, UserArgs: []string{"x"}, Lower: wrapper.StringFlags{lower},
		RootfsDir: filepath.Join(env.BaseRootfsDir, "web"), ChangeDir: filepath.Join(env.BaseChangeDir, "web"),
	}
	if err := unix.Mount(env.BaseStateDir, env.BaseStateDir, "", unix.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *unsavedHost) set(t *testing.T) {
	t.Helper()
	if err := controller.SetContainer(h.web); err != nil {
		t.Fatal(err)
	}
}

func (h *unsavedHost) setReadOnly(t *testing.T, ro bool) {
	t.Helper()
	flags := uintptr(unix.MS_REMOUNT | unix.MS_BIND)
	if ro {
		flags |= unix.MS_RDONLY
	}
	if err := unix.Mount("", env.BaseStateDir, "", flags, ""); err != nil {
		t.Fatal(err)
	}
	err := os.WriteFile(filepath.Join(env.BaseStateDir, "probe"), nil, 0o644)
	if ro != errors.Is(err, unix.EROFS) {
		t.Fatalf("read-only %v: write gave %v", ro, err)
	}
	os.Remove(filepath.Join(env.BaseStateDir, "probe"))
}

// startDaemon returns a func that kills the daemon as a crash would.
func (h *unsavedHost) startDaemon(t *testing.T) (crash func()) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "daemon")
	cmd.Env = append(os.Environ(), envUnsavedDaemon+"="+h.bin, "SANDAL_DAEMON_PID=1")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return sync.OnceFunc(func() { cmd.Process.Kill(); cmd.Wait() })
}

// running lists the live processes among the instances started so far.
func (h *unsavedHost) running(t *testing.T) (pids []int) {
	t.Helper()
	data, _ := os.ReadFile(h.starts)
	for _, f := range strings.Fields(string(data)) {
		pid, err := strconv.Atoi(f)
		if err != nil {
			t.Fatal(err)
		}
		if alive, _ := crt.IsPidRunning(pid); alive {
			pids = append(pids, pid)
		}
	}
	return pids
}

func (h *unsavedHost) recorded(t *testing.T) *config.Config {
	t.Helper()
	c, err := controller.LoadFile(config.ConfigFileLoc("web"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// recoverUnsaved has a daemon recover web while the state dir is read-only.
func (h *unsavedHost) recoverUnsaved(t *testing.T) (pid int, crash func()) {
	t.Helper()
	h.set(t)
	h.setReadOnly(t, true)
	crash = h.startDaemon(t)
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if pids := h.running(t); len(pids) == 1 {
			pid = pids[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first daemon did not recover web")
		}
	}
	time.Sleep(time.Second) // past the last save of the start
	if c := h.recorded(t); c.ContPid == pid {
		t.Fatalf("pid %d reached the read-only state dir", pid)
	}
	return pid, crash
}

// Two health-check ticks (3 s each) and a margin.
const twoTicks = 8 * time.Second

// A container recovered while the state dir was read-only has a dead pid in
// its state file. The next daemon must still see that it runs.
func TestDaemonRestartKeepsContainerWithUnsavedPid(t *testing.T) {
	if !isolatedDaemonTest(t) {
		return
	}
	h := newUnsavedHost(t)
	pid, crash := h.recoverUnsaved(t)
	crash()
	if got := h.running(t); len(got) != 1 || got[0] != pid {
		t.Fatalf("running after the daemon crash: %v, want only %d", got, pid)
	}

	defer h.startDaemon(t)()
	time.Sleep(twoTicks)
	if got := h.running(t); fmt.Sprint(got) != fmt.Sprint([]int{pid}) {
		t.Errorf("instances of web running after the daemon restart: %v, want only the first, %d", got, pid)
	}
}

// asDaemon makes the test process the first daemon: its sets go to memory,
// and what it could not write is lost with it unless it kept a copy.
func asDaemon(t *testing.T) {
	t.Helper()
	os.Args = []string{os.Args[0], "daemon"}
	if _, err := controller.Containers(); err != nil {
		t.Fatal(err)
	}
}

// A container stopped while the state dir is read-only stays stopped.
func TestDaemonRestartKeepsUnsavedStop(t *testing.T) {
	if !isolatedDaemonTest(t) {
		return
	}
	h := newUnsavedHost(t)
	asDaemon(t)
	h.set(t)
	h.setReadOnly(t, true)
	h.web.Status = "stop"
	h.set(t)

	defer h.startDaemon(t)()
	time.Sleep(twoTicks)
	if got := h.running(t); len(got) != 0 {
		t.Errorf("the stopped container was started: %v", got)
	}
}

// A container first run while the state dir is read-only has no state file.
// It must not be dropped as removed, now or after a daemon restart.
func TestDaemonKeepsContainerFirstRunReadOnly(t *testing.T) {
	if !isolatedDaemonTest(t) {
		return
	}
	h := newUnsavedHost(t)
	asDaemon(t)
	h.setReadOnly(t, true)
	h.set(t)
	reconcileState()
	if _, err := controller.GetContainer("web"); err != nil {
		t.Fatalf("dropped by the next tick: %v", err)
	}

	crash := h.startDaemon(t)
	time.Sleep(twoTicks)
	crash()
	first := h.running(t)
	defer h.startDaemon(t)()
	time.Sleep(twoTicks)
	if got := h.running(t); len(first) != 1 || fmt.Sprint(got) != fmt.Sprint(first) {
		t.Errorf("running after the first daemon: %v, after the second: %v, want the same one", first, got)
	}
}

// Once a save works again the state file is current and the copy goes.
func TestSaveDropsUnsavedCopy(t *testing.T) {
	if !isolatedDaemonTest(t) {
		return
	}
	h := newUnsavedHost(t)
	asDaemon(t)
	h.set(t)
	h.setReadOnly(t, true)
	h.web.ContPid = 4242
	h.set(t)
	if _, err := os.Stat(config.UnsavedFileLoc("web")); err != nil {
		t.Fatal(err)
	}
	h.setReadOnly(t, false)
	h.set(t)
	if _, err := os.Stat(config.UnsavedFileLoc("web")); !os.IsNotExist(err) {
		t.Errorf("copy left behind: %v", err)
	}
	if got := h.recorded(t).ContPid; got != 4242 {
		t.Errorf("state file has pid %d", got)
	}
}
