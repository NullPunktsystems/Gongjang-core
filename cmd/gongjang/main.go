// Command gongjang is the core launcher and instant cross-app Unix IPC bus
// broker for the Nullpunkt engineering suite (supervising aperture, trace, and
// any future domain app binaries).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/bus"
	"github.com/NullPunktsystems/Gongjang-core/pkg/launcher"
)

const version = "0.4.0"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	sub := os.Args[1]
	args := os.Args[2:]

	switch sub {
	case "version", "--version", "-v":
		fmt.Printf("gongjang %s\n", version)
		return
	case "help", "--help", "-h":
		printUsage()
		return
	case "daemon":
		runDaemon(args)
	case "launch":
		runLaunch(args)
	case "status":
		runStatus(args)
	case "apps":
		runApps(args)
	case "ping":
		runPing(args)
	case "watch":
		runWatch(args)
	default:
		fmt.Fprintf(os.Stderr, "gongjang: unknown command %q\n", sub)
		printUsage()
		os.Exit(1)
	}
}

func runDaemon(args []string) {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	sock := fs.String("socket", bus.DefaultSocketPath(), "Unix socket path for the core IPC bus")
	_ = fs.Parse(args)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	l := launcher.New(*sock)
	if err := l.StartBroker(ctx); err != nil {
		fatalf("start broker: %v", err)
	}
	defer func() {
		_ = l.Close()
	}()

	fmt.Printf("gongjang %s core bus listening on %s\n", version, l.SocketPath())
	<-ctx.Done()
	fmt.Println("gongjang core bus shutting down cleanly")
}

func runLaunch(args []string) {
	fs := flag.NewFlagSet("launch", flag.ExitOnError)
	sock := fs.String("socket", bus.DefaultSocketPath(), "Unix socket path for the core IPC bus")
	_ = fs.Parse(args)
	rest := fs.Args()
	if len(rest) == 0 {
		fatalf("usage: gongjang launch [--socket path] <app-id-or-bin> [app-args...]")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	l := launcher.New(*sock)
	// Start broker if not already reachable.
	startedBroker := false
	if !brokerReachable(ctx, *sock) {
		if err := l.StartBroker(ctx); err != nil {
			fatalf("start core broker: %v", err)
		}
		startedBroker = true
		defer func() {
			_ = l.Close()
		}()
	}

	proc, err := l.Launch(ctx, rest[0], rest[1:]...)
	if err != nil {
		fatalf("launch %s: %v", rest[0], err)
	}
	fmt.Printf("gongjang launched %s (pid=%d, bus=%s, embedded_broker=%v)\n",
		proc.Descriptor.ID, proc.PID, l.SocketPath(), startedBroker)
	if err := proc.Wait(); err != nil {
		fatalf("%s exited with error: %v", proc.Descriptor.ID, err)
	}
}

func runStatus(args []string) {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	sock := fs.String("socket", bus.DefaultSocketPath(), "Unix socket path for the core IPC bus")
	_ = fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	c, err := bus.Connect(ctx, *sock, bus.AppInfo{AppID: "gongjang-cli-status", DisplayName: "Gongjang CLI", Version: version})
	if err != nil {
		fatalf("core bus not reachable at %s: %v", *sock, err)
	}
	defer func() {
		_ = c.Close()
	}()

	rtt, err := c.Ping(ctx)
	if err != nil {
		fatalf("ping failed: %v", err)
	}
	apps, err := c.ListApps(ctx)
	if err != nil {
		fatalf("list apps failed: %v", err)
	}
	out, _ := json.MarshalIndent(map[string]any{
		"socket":         *sock,
		"ping_us":        rtt.Microseconds(),
		"connected_apps": apps,
	}, "", "  ")
	fmt.Println(string(out))
}

func runApps(args []string) {
	fs := flag.NewFlagSet("apps", flag.ExitOnError)
	_ = fs.Parse(args)
	l := launcher.New("")
	out, _ := json.MarshalIndent(l.InstalledApps(), "", "  ")
	fmt.Println(string(out))
}

func runPing(args []string) {
	fs := flag.NewFlagSet("ping", flag.ExitOnError)
	sock := fs.String("socket", bus.DefaultSocketPath(), "Unix socket path")
	_ = fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := bus.Connect(ctx, *sock, bus.AppInfo{AppID: "gongjang-ping", Version: version})
	if err != nil {
		fatalf("connect: %v", err)
	}
	defer func() {
		_ = c.Close()
	}()
	rtt, err := c.Ping(ctx)
	if err != nil {
		fatalf("ping: %v", err)
	}
	fmt.Printf("pong (%d us)\n", rtt.Microseconds())
}

func runWatch(args []string) {
	fs := flag.NewFlagSet("watch", flag.ExitOnError)
	sock := fs.String("socket", bus.DefaultSocketPath(), "Unix socket path")
	topic := fs.String("topic", "*", "Topic to watch (default *)")
	_ = fs.Parse(args)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	c, err := bus.Connect(ctx, *sock, bus.AppInfo{AppID: "gongjang-watch", Version: version})
	if err != nil {
		fatalf("connect: %v", err)
	}
	defer func() {
		_ = c.Close()
	}()
	if err := c.Subscribe(ctx, *topic, func(t, from string, payload json.RawMessage) {
		fmt.Printf("[%s] from=%s %s\n", t, from, string(payload))
	}); err != nil {
		fatalf("subscribe: %v", err)
	}
	fmt.Printf("watching topic %q on %s...\n", *topic, *sock)
	<-ctx.Done()
}

func brokerReachable(ctx context.Context, sock string) bool {
	pctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	c, err := bus.Connect(pctx, sock, bus.AppInfo{AppID: "gongjang-probe", Version: version})
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "gongjang: "+format+"\n", args...)
	os.Exit(1)
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `gongjang %s — Core Launcher & Instant Cross-App IPC Bus

Usage:
  gongjang <command> [flags]

Commands:
  daemon   Run the local Unix domain socket cross-app IPC broker
  launch   Launch an app binary (aperture, trace, ...) attached to the core bus
  status   Show active bus socket, ping latency, and connected apps
  apps     List discovered local app binaries
  ping     Measure core IPC round-trip latency
  watch    Stream live cross-app bus events (--topic=*)
  version  Print version
`, version)
}
