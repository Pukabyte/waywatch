package notify

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSMTP is a minimal SMTP server for tests.
type fakeSMTP struct {
	ln        net.Listener
	tlsConf   *tls.Config
	starttls  bool   // advertise STARTTLS
	rcptReply string // override the RCPT reply
	mu        sync.Mutex
	auth      string
	data      string
	sawTLS    bool
}

func testCert(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.StartTLS()
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return &tls.Config{Certificates: srv.TLS.Certificates}, pool
}

func startSMTP(t *testing.T, implicitTLS, starttls bool, tlsConf *tls.Config) *fakeSMTP {
	t.Helper()
	f := &fakeSMTP{tlsConf: tlsConf, starttls: starttls}
	var err error
	if implicitTLS {
		f.ln, err = tls.Listen("tcp", "127.0.0.1:0", tlsConf)
	} else {
		f.ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.ln.Close() })
	go func() {
		for {
			c, err := f.ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c, implicitTLS)
		}
	}()
	return f
}

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeSMTP) serve(c net.Conn, secure bool) {
	defer c.Close()
	tp := textproto.NewConn(c)
	_ = tp.PrintfLine("220 fake ESMTP")
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		switch cmd {
		case "EHLO", "HELO":
			ext := []string{"250-fake", "250-8BITMIME"}
			if f.starttls && !secure {
				ext = append(ext, "250-STARTTLS")
			}
			ext = append(ext, "250 AUTH PLAIN")
			for _, l := range ext {
				_ = tp.PrintfLine("%s", l)
			}
		case "STARTTLS":
			_ = tp.PrintfLine("220 ready")
			tc := tls.Server(c, f.tlsConf)
			if tc.Handshake() != nil {
				return
			}
			c, secure = tc, true
			tp = textproto.NewConn(tc)
			f.mu.Lock()
			f.sawTLS = true
			f.mu.Unlock()
		case "AUTH":
			parts := strings.Fields(line)
			b, _ := base64.StdEncoding.DecodeString(parts[len(parts)-1])
			f.mu.Lock()
			f.auth = string(b)
			f.mu.Unlock()
			_ = tp.PrintfLine("235 ok")
		case "MAIL":
			_ = tp.PrintfLine("250 ok")
		case "RCPT":
			if f.rcptReply != "" {
				_ = tp.PrintfLine("%s", f.rcptReply)
				continue
			}
			_ = tp.PrintfLine("250 ok")
		case "DATA":
			_ = tp.PrintfLine("354 go")
			b, _ := io.ReadAll(tp.DotReader())
			f.mu.Lock()
			f.data = string(b)
			if secure {
				f.sawTLS = true
			}
			f.mu.Unlock()
			_ = tp.PrintfLine("250 queued")
		case "QUIT":
			_ = tp.PrintfLine("221 bye")
			return
		default:
			_ = tp.PrintfLine("502 unknown")
		}
	}
}

func emailDriverFor(t *testing.T, port int, security, user string) driver {
	cfg := fmt.Sprintf(`{"host":"127.0.0.1","port":%d,"security":%q,"username":%q,"from":"Waywatch <ww@example.com>","to":["ops@example.com","b@example.com"]}`, port, security, user)
	sec := map[string]string{}
	if user != "" {
		sec["password"] = "SECRETPASS"
	}
	d, err := newDriver(KindEmail, json.RawMessage(cfg), sec)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.validate(); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestEmailStartTLSAndImplicitTLS(t *testing.T) {
	srvConf, pool := testCert(t)
	emailRootCAs = pool
	defer func() { emailRootCAs = nil }()
	for _, mode := range []string{"starttls", "tls"} {
		t.Run(mode, func(t *testing.T) {
			f := startSMTP(t, mode == "tls", mode == "starttls", srvConf)
			d := emailDriverFor(t, f.port(), mode, "alice")
			ev := sampleEvent(TrigServerOffline, time.Now())
			ev.Fields["Message"] = "Ünïcode\r\nBcc: evil@example.com"
			ev.ServerName = "Home\r\nBcc: evil@example.com"
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := d.send(ctx, nil, render(Template{}, ev, nil, false)); err != nil {
				t.Fatal(err)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if !f.sawTLS || f.auth != "\x00alice\x00SECRETPASS" {
				t.Fatalf("tls=%v auth=%q", f.sawTLS, f.auth)
			}
			hdr, body, _ := strings.Cut(f.data, "\n\n") // DotReader normalizes CRLF
			for _, want := range []string{"From: \"Waywatch\" <ww@example.com>", "To: <ops@example.com>, <b@example.com>", "Subject: ", "Content-Transfer-Encoding: quoted-printable"} {
				if !strings.Contains(hdr, want) {
					t.Fatalf("header %q missing in %q", want, hdr)
				}
			}
			if strings.Contains(hdr, "\nBcc:") {
				t.Fatalf("header injection: %q", hdr)
			}
			plain, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(body)))
			if !strings.Contains(string(plain), "Ünïcode") || !strings.Contains(string(plain), "Sent by Waywatch") {
				t.Fatalf("body %q", plain)
			}
		})
	}
}

func TestEmailRefusesDowngradeAndUntrustedCertificates(t *testing.T) {
	srvConf, _ := testCert(t)
	// STARTTLS required but not offered: nothing is sent.
	f := startSMTP(t, false, false, srvConf)
	err := emailDriverFor(t, f.port(), "starttls", "alice").send(context.Background(), nil, sampleRendered(&emailDriver{}, TrigNewUser))
	var de *deliveryError
	f.mu.Lock()
	leaked := f.data != "" || f.auth != ""
	f.mu.Unlock()
	if !errors.As(err, &de) || de.retryable || !strings.Contains(err.Error(), "STARTTLS") || leaked {
		t.Fatalf("downgrade: %v", err)
	}
	// Untrusted certificate: permanent failure.
	emailRootCAs = nil
	f = startSMTP(t, true, false, srvConf)
	err = emailDriverFor(t, f.port(), "tls", "").send(context.Background(), nil, sampleRendered(&emailDriver{}, TrigNewUser))
	if !errors.As(err, &de) || de.retryable || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("untrusted cert: %v", err)
	}
}

func TestEmailReplyClassification(t *testing.T) {
	for _, c := range []struct {
		reply     string
		retryable bool
	}{{"550 no such user", false}, {"451 try later", true}} {
		f := startSMTP(t, false, false, nil)
		f.rcptReply = c.reply
		err := emailDriverFor(t, f.port(), "none", "").send(context.Background(), nil, sampleRendered(&emailDriver{}, TrigNewUser))
		var de *deliveryError
		if !errors.As(err, &de) || de.retryable != c.retryable {
			t.Fatalf("%s: %#v", c.reply, err)
		}
	}
	// Plain delivery without authentication works when explicitly chosen.
	f := startSMTP(t, false, false, nil)
	if err := emailDriverFor(t, f.port(), "none", "").send(context.Background(), nil, sampleRendered(&emailDriver{}, TrigNewUser)); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.Contains(f.data, "Subject:") {
		t.Fatal("no message")
	}
}
