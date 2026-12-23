package dropbox

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestCancelledBrowserLoginReleasesListener(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = waitToken(ctx, ln, "state", redirectSpec{})
	ln.Close()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("授权取消结果错误 %v", err)
	}
	retry, err := net.Listen("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	retry.Close()
}
