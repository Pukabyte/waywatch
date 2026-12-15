package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/url"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/events"
	"github.com/TaakoOfficial/waywatch/internal/security"
)

// TLSStatus is the payload of server.tls events: the validity of the
// certificate presented by an https media server URL.
type TLSStatus struct {
	ServerID int64     `json:"server_id"`
	Host     string    `json:"host"`
	NotAfter time.Time `json:"not_after"`
	Subject  string    `json:"subject"`
	Issuer   string    `json:"issuer"`
}

// probeTLS performs a TLS handshake with the host of rawURL and returns the
// leaf certificate's validity. Chain verification is skipped on purpose:
// the probe sends no application data and only reads the expiry date, which
// must stay readable even when the certificate has already expired or is
// signed by a private CA. Notification deliveries always verify
// certificates. The connection follows the same destination policy as media
// server connections.
func probeTLS(ctx context.Context, rawURL string) (*TLSStatus, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" {
		return nil, errors.New("not an https URL")
	}
	host, port := u.Hostname(), u.Port()
	if port == "" {
		port = "443"
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	d := &tls.Dialer{
		NetDialer: security.NewDialer(security.DestPolicy{AllowPrivate: true, AllowLoopback: true}),
		Config:    &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}, //nolint:gosec // read-only expiry probe, see above
	}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	tc, ok := conn.(*tls.Conn)
	if !ok {
		return nil, errors.New("not a TLS connection")
	}
	certs := tc.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return nil, errors.New("no certificate presented")
	}
	leaf := certs[0]
	return &TLSStatus{Host: net.JoinHostPort(host, port), NotAfter: leaf.NotAfter.UTC(), Subject: leaf.Subject.CommonName, Issuer: leaf.Issuer.CommonName}, nil
}

// CheckTLS probes every enabled https server once and publishes server.tls
// events. Probe failures are logged at debug level only: reachability is
// already reported by the server status notifications.
func (s *Service) CheckTLS(ctx context.Context) {
	list, err := s.servers.List(ctx)
	if err != nil {
		return
	}
	for _, sv := range list {
		if ctx.Err() != nil {
			return
		}
		if !sv.Enabled {
			continue
		}
		u, err := url.Parse(sv.URL)
		if err != nil || u.Scheme != "https" {
			continue
		}
		st, err := probeTLS(ctx, sv.URL)
		if err != nil {
			s.log.Debug("TLS certificate check failed", "server_id", sv.ID, "err", err)
			continue
		}
		st.ServerID = sv.ID
		s.hub.Publish(events.Event{Topic: events.TopicServerTLS, ServerID: sv.ID, Data: *st})
	}
}

func (s *Service) tlsLoop(ctx context.Context) {
	t := time.NewTimer(s.opts.TLSCheckDelay)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.CheckTLS(ctx)
			t.Reset(s.opts.TLSCheckInterval)
		}
	}
}
