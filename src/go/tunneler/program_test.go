package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	ft "phenix/web/forward/forwardtypes"
)

// programEnv names the phenix-tunneler program to test, such as an installed
// release build. Without it, the test builds the program.
const programEnv = "PHENIX_TUNNELER"

// The program connects to phēnix, listens on the port of a forward that phēnix
// has, lists it, and carries its traffic.
func TestProgramForwardsTraffic(t *testing.T) {
	const timeout = 30 * time.Second

	var (
		program = tunnelerProgram(t)
		forward = ft.Listener{Exp: "exp", VM: "vm", SrcPort: freeTCPPort(t), DstHost: "10.0.0.1", DstPort: 22}
		phenix  = fakePhenix(t, forward)
		dir     = shortTempDir(t)
	)

	// the unix socket that serve and list share is in the temporary directory
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), program, args...)
		cmd.Env = append(os.Environ(), "TMPDIR="+dir, "TMP="+dir)

		return cmd
	}

	var output strings.Builder

	serve := command("serve", phenix)
	serve.Stdout, serve.Stderr = &output, &output

	if err := serve.Start(); err != nil {
		t.Fatalf("starting %s serve: %v", program, err)
	}

	t.Cleanup(func() {
		_ = serve.Process.Kill()
		_ = serve.Wait()

		if t.Failed() {
			t.Logf("output of serve:\n%s", output.String())
		}
	})

	// serve opens the socket after it listens on the port of each forward
	var list []byte

	for deadline := time.Now().Add(timeout); ; time.Sleep(100 * time.Millisecond) {
		var err error
		if list, err = command("list").CombinedOutput(); err == nil {
			break
		}

		if time.Now().After(deadline) {
			t.Fatalf("list still fails after %s: %v\n%s", timeout, err, list)
		}
	}

	port := strconv.Itoa(forward.SrcPort)
	for _, want := range []string{forward.Exp, forward.VM, forward.DstHost, port, "true"} {
		if !strings.Contains(string(list), want) {
			t.Errorf("list output does not contain %q:\n%s", want, list)
		}
	}

	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), timeout)
	if err != nil {
		t.Fatalf("connecting to the forward: %v", err)
	}

	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(timeout))

	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatalf("writing to the forward: %v", err)
	}

	got := make([]byte, len("ping"))
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != "ping" {
		t.Errorf("the forward answered %q (error %v), want the echo of %q", got, err, "ping")
	}
}

// serve reads the password from the terminal and logs in with it. Backspace
// removes the whole é, which is two bytes.
func TestProgramLogsInWithPassword(t *testing.T) {
	const want = "jdoe:secret"

	logins := make(chan string, 1)

	// refuses the login, so that serve ends
	phenix := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, _ := r.BasicAuth()
		logins <- user + ":" + password

		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(phenix.Close)

	serve := exec.CommandContext(t.Context(), tunnelerProgram(t), "serve", phenix.URL, "--username", "jdoe")
	serve.Stdin = typeInTerminal(t, "secreté\b\r")
	serve.WaitDelay = time.Second

	stop := time.AfterFunc(30*time.Second, func() { _ = serve.Process.Kill() })
	defer stop.Stop()

	out, err := serve.CombinedOutput()

	select {
	case got := <-logins:
		if got != want {
			t.Errorf("serve logged in as %q, want %q", got, want)
		}
	default:
		t.Errorf("serve ended without a login: %v\n%s", err, out)
	}
}

// tunnelerProgram gives the path of the program that programEnv names, or of a new build.
func tunnelerProgram(t *testing.T) string {
	t.Helper()

	if program := os.Getenv(programEnv); program != "" {
		return program
	}

	program := filepath.Join(t.TempDir(), "phenix-tunneler.exe")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("building the tunneler: %v\n%s", err, out)
	}

	return program
}

// fakePhenix serves the routes that the serve command uses, for one running
// experiment with one VM and its forward. The VM echoes what it gets.
func fakePhenix(t *testing.T, forward ft.Listener) string {
	t.Helper()

	const vms = "/api/v1/experiments/exp/vms"

	mux := http.NewServeMux()

	for path, body := range map[string]any{
		"/api/v1/experiments": map[string]any{"experiments": []any{map[string]any{"name": "exp", "running": true}}},
		vms:                   map[string]any{"vms": []any{map[string]any{"name": "vm"}}},
		vms + "/vm/forwards":  map[string]any{"listeners": []ft.Listener{forward}},
	} {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(body) })
	}

	echo := websocket.Handler(func(ws *websocket.Conn) { _, _ = io.Copy(ws, ws) })
	mux.Handle("/api/v1/ws", echo)
	mux.Handle(vms+"/vm/forwards/10.0.0.1/22/ws", echo)

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return server.URL
}
