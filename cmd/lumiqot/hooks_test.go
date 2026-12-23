package main

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListHooks(t *testing.T) {
	root := t.TempDir()
	var out bytes.Buffer
	if err := listHooks(&out, root, true); err != nil || out.String() != "[]\n" {
		t.Fatal(out.String(), err)
	}
	dir := filepath.Join(root, "repository.pushed")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "taskdex"), nil, 0700); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := listHooks(&out, root, false); err != nil || !strings.Contains(out.String(), "repository.pushed  taskdex  ready") {
		t.Fatal(out.String(), err)
	}
}

func TestNotifySystemd(t *testing.T) {
	if err := notifySystemd("", "READY=1"); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "notify")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := notifySystemd(socket, "READY=1"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	if err != nil || string(buf[:n]) != "READY=1" {
		t.Fatal(string(buf[:n]), err)
	}
}
