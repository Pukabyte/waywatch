package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/security"
)

// emailRootCAs overrides the trusted roots (tests only). nil = system roots.
var emailRootCAs *x509.CertPool

// SMTP with STARTTLS (default), implicit TLS or, only when explicitly
// chosen, no encryption. Certificates are always verified.
var emailSpec = &kindSpec{
	info: KindInfo{Kind: KindEmail, Name: "Email (SMTP)", Available: true,
		Docs: "Port 587 normally uses starttls, port 465 uses tls. Choose none only for a trusted relay on your network; credentials are never sent unencrypted except to localhost.",
		Fields: []FieldSpec{
			{Key: "host", Type: "string", Required: true, Description: "SMTP server host name"},
			{Key: "port", Type: "int", Default: 587, Description: "SMTP port"},
			{Key: "security", Type: "enum", Options: []any{"starttls", "tls", "none"}, Default: "starttls", Description: "starttls (required, no downgrade), tls (implicit TLS) or none (plain text)"},
			{Key: "username", Type: "string", Description: "SMTP user name (empty = no authentication)"},
			{Key: "password", Type: "string", Secret: true, Description: "SMTP password"},
			{Key: "from", Type: "string", Required: true, Description: "Sender address, for example Waywatch <waywatch@example.com>"},
			{Key: "to", Type: "string_list", Required: true, Description: "Recipient addresses (at most 20)"},
		}},
	build: func(cfg json.RawMessage, sec map[string]string) (driver, error) {
		d := &emailDriver{password: sec["password"]}
		d.cfg.Port = 587
		d.cfg.Security = "starttls"
		return d, strictDecode(cfg, &d.cfg)
	},
}

type emailDriver struct {
	noEscape
	cfg struct {
		Host     string   `json:"host"`
		Port     int      `json:"port"`
		Security string   `json:"security"`
		Username string   `json:"username,omitempty"`
		From     string   `json:"from"`
		To       []string `json:"to"`
	}
	password string
	now      func() time.Time
}

func (d *emailDriver) validate() error {
	c := &d.cfg
	c.Host = strings.TrimSpace(c.Host)
	if c.Host == "" || len(c.Host) > 253 || strings.ContainsAny(c.Host, " /:@\r\n") {
		return errors.New("host must be a host name or IP address without port")
	}
	if c.Port < 1 || c.Port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	switch c.Security {
	case "starttls", "tls", "none":
	default:
		return errors.New("security must be starttls, tls or none")
	}
	if strings.ContainsAny(c.Username, "\r\n") || len(c.Username) > 256 {
		return errors.New("invalid username")
	}
	if c.Username != "" && d.password == "" {
		return errors.New("password is required with a username")
	}
	if _, err := mail.ParseAddress(c.From); err != nil {
		return fmt.Errorf("from is not a valid address: %v", err)
	}
	if len(c.To) == 0 || len(c.To) > 20 {
		return errors.New("to needs 1 to 20 recipient addresses")
	}
	for _, t := range c.To {
		if _, err := mail.ParseAddress(t); err != nil {
			return fmt.Errorf("to: %q is not a valid address", t)
		}
	}
	return nil
}

func (d *emailDriver) subject(r *Rendered) string {
	s := strings.Join(strings.Fields(r.Title), " ") // no CR/LF: prevents header injection
	return truncateRunes(s, 200)
}

func (d *emailDriver) textBody(r *Rendered) string {
	return r.Body + "\n\n-- \nSent by Waywatch (" + string(r.event.Trigger) + ")\n"
}

func (d *emailDriver) payload(r *Rendered) any {
	return map[string]any{"from": d.cfg.From, "to": d.cfg.To, "subject": d.subject(r), "text": d.textBody(r)}
}

// message builds an RFC 5322 message with a quoted-printable UTF-8 body.
func (d *emailDriver) message(r *Rendered, from *mail.Address, to []*mail.Address) ([]byte, error) {
	now := time.Now
	if d.now != nil {
		now = d.now
	}
	var b bytes.Buffer
	rcpts := make([]string, len(to))
	for i, a := range to {
		rcpts[i] = a.String()
	}
	domain := "waywatch.invalid"
	if at := strings.LastIndex(from.Address, "@"); at >= 0 {
		domain = from.Address[at+1:]
	}
	fmt.Fprintf(&b, "From: %s\r\n", from.String())
	fmt.Fprintf(&b, "To: %s\r\n", strings.Join(rcpts, ", "))
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", d.subject(r)))
	fmt.Fprintf(&b, "Date: %s\r\n", now().Format(time.RFC1123Z))
	fmt.Fprintf(&b, "Message-ID: <%s@%s>\r\n", security.RandomToken(12), domain)
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Auto-Submitted: auto-generated\r\n")
	if r.html != "" {
		if err := d.writeAlternative(&b, r); err != nil {
			return nil, err
		}
		return b.Bytes(), nil
	}
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: quoted-printable\r\n")
	b.WriteString("\r\n")
	if err := writeQP(&b, d.textBody(r)); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// writeQP writes s quoted-printable encoded with CRLF line endings.
func writeQP(w io.Writer, s string) error {
	qp := quotedprintable.NewWriter(w)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if _, err := qp.Write([]byte(strings.ReplaceAll(s, "\n", "\r\n"))); err != nil {
		return err
	}
	return qp.Close()
}

// writeAlternative writes a multipart/alternative body (text, then HTML).
// Inline images are attached next to the HTML part in a multipart/related
// container and referenced from the HTML as cid: URLs, which mail clients
// display without loading anything remote.
func (d *emailDriver) writeAlternative(b *bytes.Buffer, r *Rendered) error {
	alt := multipart.NewWriter(b)
	fmt.Fprintf(b, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", alt.Boundary())
	tp, err := alt.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/plain; charset=utf-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return err
	}
	if err := writeQP(tp, d.textBody(r)); err != nil {
		return err
	}
	htmlHeader := textproto.MIMEHeader{
		"Content-Type":              {"text/html; charset=utf-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	}
	if len(r.inline) == 0 {
		hp, err := alt.CreatePart(htmlHeader)
		if err != nil {
			return err
		}
		if err := writeQP(hp, r.html); err != nil {
			return err
		}
		return alt.Close()
	}
	var rel bytes.Buffer
	rw := multipart.NewWriter(&rel)
	rp, err := alt.CreatePart(textproto.MIMEHeader{"Content-Type": {fmt.Sprintf("multipart/related; boundary=%q; type=\"text/html\"", rw.Boundary())}})
	if err != nil {
		return err
	}
	hp, err := rw.CreatePart(htmlHeader)
	if err != nil {
		return err
	}
	if err := writeQP(hp, r.html); err != nil {
		return err
	}
	for _, im := range r.inline {
		ip, err := rw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {im.ContentType},
			"Content-Transfer-Encoding": {"base64"},
			"Content-ID":                {"<" + im.ContentID + ">"},
			"Content-Disposition":       {"inline"},
		})
		if err != nil {
			return err
		}
		enc := base64.StdEncoding.EncodeToString(im.Data)
		for len(enc) > 76 {
			if _, err := io.WriteString(ip, enc[:76]+"\r\n"); err != nil {
				return err
			}
			enc = enc[76:]
		}
		if _, err := io.WriteString(ip, enc+"\r\n"); err != nil {
			return err
		}
	}
	if err := rw.Close(); err != nil {
		return err
	}
	if _, err := rp.Write(rel.Bytes()); err != nil {
		return err
	}
	return alt.Close()
}

// smtpError classifies SMTP failures: 4xx replies and network errors are
// retried, 5xx replies are permanent.
func smtpError(stage string, err error) error {
	var te *textproto.Error
	if errors.As(err, &te) {
		msg := fmt.Sprintf("email: %s: %d %s", stage, te.Code, truncateRunes(te.Msg, 200))
		if te.Code >= 400 && te.Code < 500 {
			return retryablef(0, "%s", msg)
		}
		return permanentf("%s", msg)
	}
	if errors.Is(err, security.ErrDestinationBlocked) {
		return permanentf("email: %s: %v", stage, err)
	}
	var unk x509.UnknownAuthorityError
	var host x509.HostnameError
	var inv x509.CertificateInvalidError
	if errors.As(err, &unk) || errors.As(err, &host) || errors.As(err, &inv) {
		return permanentf("email: %s: certificate verification failed: %v", stage, err)
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return retryablef(0, "email: %s: timed out", stage)
	}
	if strings.Contains(err.Error(), "unencrypted connection") {
		return permanentf("email: %s: refusing to send the password over an unencrypted connection; use starttls or tls", stage)
	}
	return retryablef(0, "email: %s: %v", stage, err)
}

// send ignores the HTTP client; it dials with the same destination policy.
func (d *emailDriver) send(ctx context.Context, _ *http.Client, r *Rendered) error {
	c := d.cfg
	from, err := mail.ParseAddress(c.From)
	if err != nil {
		return permanentf("email: invalid from address")
	}
	to := make([]*mail.Address, 0, len(c.To))
	for _, t := range c.To {
		a, err := mail.ParseAddress(t)
		if err != nil {
			return permanentf("email: invalid recipient %q", t)
		}
		to = append(to, a)
	}
	msg, err := d.message(r, from, to)
	if err != nil {
		return permanentf("email: build message: %v", err)
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	deadline, _ := ctx.Deadline()
	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	dialer := security.NewDialer(security.DestPolicy{AllowPrivate: true, AllowLoopback: true})
	tlsConf := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12, RootCAs: emailRootCAs}
	var conn net.Conn
	if c.Security == "tls" {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConf}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return smtpError("connect", err)
	}
	_ = conn.SetDeadline(deadline)
	// Close the connection if the context ends mid-conversation.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	cl, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		conn.Close()
		return smtpError("greeting", err)
	}
	defer cl.Close()
	if c.Security == "starttls" {
		if ok, _ := cl.Extension("STARTTLS"); !ok {
			return permanentf("email: the server does not offer STARTTLS; choose tls or (on a trusted network only) none")
		}
		if err := cl.StartTLS(tlsConf); err != nil {
			return smtpError("starttls", err)
		}
	}
	if c.Username != "" {
		if ok, _ := cl.Extension("AUTH"); !ok {
			return permanentf("email: the server does not offer authentication")
		}
		if err := cl.Auth(smtp.PlainAuth("", c.Username, d.password, c.Host)); err != nil {
			return smtpError("auth", err)
		}
	}
	if err := cl.Mail(from.Address); err != nil {
		return smtpError("mail from", err)
	}
	for _, a := range to {
		if err := cl.Rcpt(a.Address); err != nil {
			return smtpError("rcpt to", err)
		}
	}
	w, err := cl.Data()
	if err != nil {
		return smtpError("data", err)
	}
	if _, err := w.Write(msg); err != nil {
		return smtpError("data", err)
	}
	if err := w.Close(); err != nil {
		return smtpError("data", err)
	}
	_ = cl.Quit()
	return nil
}
