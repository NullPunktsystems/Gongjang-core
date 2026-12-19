package bus

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkBusListApps(b *testing.B) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	sock := filepath.Join(b.TempDir(), "bench_bus.sock")
	broker := NewBroker(sock)
	if err := broker.Start(ctx); err != nil {
		b.Fatalf("broker start: %v", err)
	}
	defer func() { _ = broker.Close() }()

	c1, err := Connect(ctx, sock, AppInfo{AppID: "cad-app", DisplayName: "CAD App", Version: "1.0.0"})
	if err != nil {
		b.Fatalf("connect c1: %v", err)
	}
	defer func() { _ = c1.Close() }()

	c2, err := Connect(ctx, sock, AppInfo{AppID: "eda-app", DisplayName: "EDA App", Version: "1.0.0"})
	if err != nil {
		b.Fatalf("connect c2: %v", err)
	}
	defer func() { _ = c2.Close() }()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		apps, err := c1.ListApps(ctx)
		if err != nil || len(apps) != 2 {
			b.Fatalf("ListApps failed: len=%d err=%v", len(apps), err)
		}
	}
}

func BenchmarkBusPublishDeliver(b *testing.B) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	sock := filepath.Join(b.TempDir(), "bench_pub.sock")
	broker := NewBroker(sock)
	if err := broker.Start(ctx); err != nil {
		b.Fatalf("broker start: %v", err)
	}
	defer func() { _ = broker.Close() }()

	pub, err := Connect(ctx, sock, AppInfo{AppID: "pub-app", DisplayName: "Pub", Version: "1.0.0"})
	if err != nil {
		b.Fatalf("connect pub: %v", err)
	}
	defer func() { _ = pub.Close() }()

	sub, err := Connect(ctx, sock, AppInfo{AppID: "sub-app", DisplayName: "Sub", Version: "1.0.0"})
	if err != nil {
		b.Fatalf("connect sub: %v", err)
	}
	defer func() { _ = sub.Close() }()

	got := make(chan struct{}, 1)
	if err := sub.Subscribe(ctx, TopicArtifactUpdate, func(_, _ string, _ json.RawMessage) {
		select {
		case got <- struct{}{}:
		default:
		}
	}); err != nil {
		b.Fatalf("subscribe: %v", err)
	}
	payload := json.RawMessage(`{"kind":"board","rev":1}`)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := pub.Publish(ctx, TopicArtifactUpdate, payload); err != nil {
			b.Fatalf("publish: %v", err)
		}
		<-got
	}
}
