package integration

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/daubert/voiceinput/browser-bridge/internal/control"
	"github.com/daubert/voiceinput/browser-bridge/internal/gateway"
	"github.com/daubert/voiceinput/browser-bridge/internal/lifecycle"
	"github.com/daubert/voiceinput/browser-bridge/internal/protocol"
)

func TestStage2NativeHostThinShimFullDuplexHandshake(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket integration test")
	}
	bin := buildTestBinary(t)
	tmp, err := os.MkdirTemp("/tmp", "vib-s2-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })

	bridgeDir := filepath.Join(tmp, "bridge")
	logDir := filepath.Join(tmp, "logs")
	sockPath := filepath.Join(bridgeDir, "daemon.sock")

	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	freePort := probeLn.Addr().(*net.TCPAddr).Port
	_ = probeLn.Close()

	daemonCmd := exec.Command(bin, "daemon",
		"--bridge-dir", bridgeDir,
		"--control-sock", sockPath,
		"--log-dir", logDir,
		"--ws-port", strconv.Itoa(freePort),
	)
	daemonStdout, err := daemonCmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := daemonCmd.Start(); err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	defer func() {
		cli := control.NewClient(sockPath)
		_ = cli.Call(context.Background(), control.MethodShutdown, control.ShutdownParams{Reason: lifecycle.ExitCleanShutdown}, nil)
		_ = daemonCmd.Wait()
	}()

	ev := readReadyEvent(t, daemonStdout, 5*time.Second)
	if ev["event"] != "ready" {
		t.Fatalf("expected daemon ready, got %+v", ev)
	}

	// Launch real `voiceinput-bridge native-host` shim and speak Chrome 4-byte LE Native Messaging frames!
	shimCmd := exec.Command(bin, "native-host",
		"--bridge-dir", bridgeDir,
		"--control-sock", sockPath,
		"--log-dir", logDir,
	)
	shimIn, err := shimCmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	shimOut, err := shimCmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := shimCmd.Start(); err != nil {
		t.Fatalf("start native-host: %v", err)
	}
	defer func() {
		_ = shimIn.Close()
		_ = shimCmd.Wait()
	}()

	helloEnv, _ := protocol.NewEnvelope(protocol.TypeHello, protocol.HelloPayload{
		ClientInstanceID: "chrome_native_e2e",
		BrowserType:      "chrome",
		ExtensionVersion: "0.1.0",
		Transport:        "native_messaging",
		Windows:          []protocol.WindowSummary{{WindowID: 7, Focused: true, ActiveTabID: 701}},
	})
	rawHello, _ := helloEnv.Encode()
	if err := gateway.WriteNativeFrame(shimIn, rawHello); err != nil {
		t.Fatalf("write hello native frame: %v", err)
	}

	ackFrame, err := gateway.ReadNativeFrame(shimOut)
	if err != nil {
		t.Fatalf("read hello.ack native frame: %v", err)
	}
	ackEnv, err := protocol.DecodeEnvelope(ackFrame)
	if err != nil || ackEnv.Type != protocol.TypeHelloAck {
		t.Fatalf("expected hello.ack over native-host, got %+v err=%v", ackEnv, err)
	}

	// Confirm daemon control RPC sees 1 connected browser through the sole singleton daemon!
	cli := control.NewClient(sockPath)
	var health control.HealthResult
	if err := cli.Call(context.Background(), control.MethodHealth, nil, &health); err != nil {
		t.Fatalf("bridge.health: %v", err)
	}
	if health.ConnectedCount != 1 {
		t.Fatalf("expected connectedBrowsers=1 via native-host shim, got %d", health.ConnectedCount)
	}
}
