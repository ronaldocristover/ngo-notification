package provider_test

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"ngo-notification/internal/domain"
	"ngo-notification/internal/provider"
)

type fakeSMTP struct {
	ln    net.Listener
	msgs  chan string
	mu    sync.Mutex
	auths []string
}

func startFakeSMTP(t *testing.T) *fakeSMTP {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &fakeSMTP{ln: ln, msgs: make(chan string, 1)}
	go s.serve()
	t.Cleanup(func() {
		_ = ln.Close()
	})
	return s
}

func (s *fakeSMTP) port() string {
	_, port, err := net.SplitHostPort(s.ln.Addr().String())
	if err != nil {
		return ""
	}
	return port
}

func (s *fakeSMTP) authCommands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.auths...)
}

func (s *fakeSMTP) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *fakeSMTP) handle(conn net.Conn) {
	defer conn.Close()

	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	write := func(line string) {
		_, _ = fmt.Fprintf(w, "%s\r\n", line)
		_ = w.Flush()
	}

	write("220 localhost ESMTP")

	var data strings.Builder
	inData := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")

		if inData {
			if line == "." {
				write("250 2.0.0 OK")
				inData = false
				select {
				case s.msgs <- data.String():
				default:
				}
				data.Reset()
				continue
			}
			if strings.HasPrefix(line, "..") {
				line = line[1:]
			}
			data.WriteString(line)
			data.WriteByte('\n')
			continue
		}

		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"):
			write("250-localhost")
			write("250 AUTH PLAIN")
		case strings.HasPrefix(upper, "HELO"):
			write("250 localhost")
		case strings.HasPrefix(upper, "AUTH"):
			s.mu.Lock()
			s.auths = append(s.auths, line)
			s.mu.Unlock()
			write("235 2.7.0 Authentication successful")
		case strings.HasPrefix(upper, "MAIL FROM"):
			write("250 2.1.0 OK")
		case strings.HasPrefix(upper, "RCPT TO"):
			write("250 2.1.5 OK")
		case upper == "DATA":
			write("354 End data with <CR><LF>.<CR><LF>")
			inData = true
		case upper == "QUIT":
			write("221 2.0.0 Bye")
			return
		default:
			write("250 OK")
		}
	}
}

func TestSMTPProvider_Name(t *testing.T) {
	if provider.NewSMTP().Name() != "smtp" {
		t.Fatalf("unexpected name: %q", provider.NewSMTP().Name())
	}
}

func TestSMTPProvider_SendHTML(t *testing.T) {
	srv := startFakeSMTP(t)
	cfg := domain.ProviderConfig{
		Host:      "localhost",
		Port:      srv.port(),
		FromEmail: "noreply@test.com",
		FromName:  "NGO",
	}
	email := &domain.Email{
		To:        []string{"user@test.com"},
		Cc:        []string{"cc@test.com"},
		Bcc:       []string{"bcc@test.com"},
		Subject:   "Hello",
		HTMLBody:  "<h1>Hi</h1>",
		PlainBody: "plain fallback",
	}

	id, err := provider.NewSMTP().Send(context.Background(), email, cfg)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(id) != 32 {
		t.Fatalf("expected 32-char message id, got %q", id)
	}

	msg := waitForMessage(t, srv)
	for _, want := range []string{
		"From: NGO <noreply@test.com>",
		"To: user@test.com",
		"Cc: cc@test.com",
		"Subject: Hello",
		"Content-Type: text/html; charset=UTF-8",
		"<h1>Hi</h1>",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message missing %q:\n%s", want, msg)
		}
	}
	if len(srv.authCommands()) != 0 {
		t.Fatalf("expected no AUTH without api key, got %v", srv.authCommands())
	}
}

func TestSMTPProvider_SendPlainWithAuth(t *testing.T) {
	srv := startFakeSMTP(t)
	cfg := domain.ProviderConfig{
		Host:      "localhost",
		Port:      srv.port(),
		FromEmail: "noreply@test.com",
		FromName:  "NGO",
		APIKey:    "secret",
	}
	email := &domain.Email{
		To:        []string{"user@test.com"},
		Subject:   "Plain",
		PlainBody: "hello plain",
	}

	if _, err := provider.NewSMTP().Send(context.Background(), email, cfg); err != nil {
		t.Fatalf("Send: %v", err)
	}

	msg := waitForMessage(t, srv)
	if !strings.Contains(msg, "Content-Type: text/plain; charset=UTF-8") || !strings.Contains(msg, "hello plain") {
		t.Fatalf("unexpected plain message:\n%s", msg)
	}
	if strings.Contains(msg, "Cc:") {
		t.Fatalf("unexpected Cc header:\n%s", msg)
	}
	auths := srv.authCommands()
	if len(auths) != 1 || !strings.HasPrefix(strings.ToUpper(auths[0]), "AUTH PLAIN ") {
		t.Fatalf("expected AUTH PLAIN, got %v", auths)
	}
}

func TestSMTPProvider_SendError(t *testing.T) {
	srv := startFakeSMTP(t)
	port := srv.port()
	_ = srv.ln.Close()

	_, err := provider.NewSMTP().Send(
		context.Background(),
		&domain.Email{To: []string{"user@test.com"}, Subject: "Hello", PlainBody: "hi"},
		domain.ProviderConfig{Host: "localhost", Port: port, FromEmail: "noreply@test.com"},
	)
	if err == nil {
		t.Fatal("expected SMTP error for closed server")
	}
}

func waitForMessage(t *testing.T, srv *fakeSMTP) string {
	t.Helper()
	select {
	case msg := <-srv.msgs:
		return msg
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SMTP message")
		return ""
	}
}
