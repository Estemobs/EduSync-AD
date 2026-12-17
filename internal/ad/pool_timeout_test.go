package ad

import (
	"net"
	"testing"
	"time"
)

// A controller that accepts TCP but never answers must not block NewPool
// beyond the configured timeout (#41).
func TestNewPoolSilentControllerTimesOut(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close() // hold the connection open, never reply
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	start := time.Now()
	_, err = NewPool(Config{
		Domain: "test.local", Controller: "127.0.0.1", Port: port, UseLDAPS: true,
		BindDN: "admin", BindPassword: "x", Timeout: 300 * time.Millisecond, TLSSkipVerify: true,
	})
	if err == nil {
		t.Fatal("expected an error from a silent controller")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("NewPool took %v, want about the 300ms timeout", d)
	}
}
