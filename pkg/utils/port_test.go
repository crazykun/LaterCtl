package utils

import (
	"errors"
	"net"
	"strconv"
	"testing"
)

func TestIsPortInUseChecksListenerWhenConnectFails(t *testing.T) {
	originalDialer := tcpDialer
	originalListening := systemPortListening
	tcpDialer = &net.Dialer{Timeout: 1}
	defer func() {
		tcpDialer = originalDialer
		systemPortListening = originalListening
	}()

	called := false
	systemPortListening = func(port string) (bool, error) {
		called = true
		return port == "8901", nil
	}
	inUse, err := IsPortInUse("8901")
	if err != nil || !inUse || !called {
		t.Fatalf("IsPortInUse = %v, %v, listener checked = %v", inUse, err, called)
	}

	inUse, err = IsPortInUse("8902")
	if err != nil || inUse {
		t.Fatalf("released port = %v, %v", inUse, err)
	}
}

func TestIsPortInUseReturnsListenerCheckError(t *testing.T) {
	originalDialer := tcpDialer
	originalListening := systemPortListening
	tcpDialer = &net.Dialer{Timeout: 1}
	defer func() {
		tcpDialer = originalDialer
		systemPortListening = originalListening
	}()
	systemPortListening = func(string) (bool, error) {
		return false, errors.New("listener check unavailable")
	}
	if _, err := IsPortInUse("8901"); err == nil {
		t.Fatal("expected listener check error instead of reporting stopped")
	}
}

func TestIsPortListeningFromSystem(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	listening, err := isPortListeningFromSystem(port)
	if err != nil || !listening {
		t.Fatalf("isPortListeningFromSystem(%s) = %v, %v", port, listening, err)
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	listening, err = isPortListeningFromSystem(port)
	if err != nil || listening {
		t.Fatalf("closed port = %v, %v", listening, err)
	}
}
