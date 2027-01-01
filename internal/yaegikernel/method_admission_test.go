package yaegikernel

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMethodAdmissionCgroupHeadroom(t *testing.T) {
	dir := t.TempDir()
	for file, value := range map[string]string{"memory.max": "1024", "memory.current": "960"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := methodHeadroom(2048, dir); err != nil || n != 64 {
		t.Fatal(n, err)
	}
	if n, err := methodHeadroom(32, dir); err != nil || n != 32 {
		t.Fatal(n, err)
	}
}

func TestMethodEgressOversize(t *testing.T) {
	host, peer, err := SocketPair()
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	defer peer.Close()
	w := &DeskSessionWorker{framed: NewFramedConn(host)}
	data, _ := json.Marshal(strings.Repeat("x", MaxFramePayload-2))
	done := make(chan error, 1)
	go func() {
		_, raw, err := NewFramedConn(peer).ReadFrame()
		var resp BrokerResponse
		if err == nil {
			err = json.Unmarshal(raw, &resp)
		}
		if err == nil && (resp.RequestID != "id" || resp.Success || !strings.Contains(resp.Error, "frame")) {
			t.Errorf("invalid refusal, %d bytes", len(raw))
		}
		done <- err
	}()
	w.writeEgressResult("id", data, nil)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("hung worker")
	}
}

func TestMethodEgressTransportFailureClosesReader(t *testing.T) {
	host, peer, err := SocketPair()
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	defer peer.Close()
	// A write can fail while the reader still waits on a live socket.
	if err := host.SetWriteDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	w := &DeskSessionWorker{framed: NewFramedConn(host)}
	w.writeEgressResult("id", nil, nil)
	if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	if _, err := peer.Read(b[:]); err != io.EOF {
		t.Fatalf("worker transport still open: %v", err)
	}
}
