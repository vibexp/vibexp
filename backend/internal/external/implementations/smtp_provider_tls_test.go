package implementations

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darkrockmountain/gomail"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/external"
)

// tlsRelay is a loopback SMTP server for the TLS modes (#1602). It can offer
// STARTTLS, speak TLS from the first byte, or neither, and records whether the
// client ever sent MAIL and whether the connection was encrypted by then.
type tlsRelay struct {
	listener net.Listener
	config   *tls.Config
	// offerSTARTTLS lists STARTTLS in the EHLO reply.
	offerSTARTTLS bool
	// implicit wraps the connection in TLS before the greeting.
	implicit bool

	mu        sync.Mutex
	mailSeen  bool
	tlsAtMail bool
	accepted  bool
	done      chan struct{}
}

// testCertificate is a self-signed certificate for 127.0.0.1, and the pool
// that trusts it.
func testCertificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "relay.test"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

// trustTestCertificate makes the transport trust the relay's certificate for
// the duration of the test.
func trustTestCertificate(t *testing.T, pool *x509.CertPool) {
	t.Helper()
	previous := smtpRootCAs
	smtpRootCAs = pool
	t.Cleanup(func() { smtpRootCAs = previous })
}

// startTLSRelay starts a relay with a certificate the transport trusts.
func startTLSRelay(t *testing.T, offerSTARTTLS, implicit bool) *tlsRelay {
	t.Helper()
	cert, pool := testCertificate(t)
	trustTestCertificate(t, pool)
	return startTLSRelayWith(t, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, offerSTARTTLS, implicit)
}

func startTLSRelayWith(t *testing.T, config *tls.Config, offerSTARTTLS, implicit bool) *tlsRelay {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	relay := &tlsRelay{
		listener: listener, config: config, offerSTARTTLS: offerSTARTTLS, implicit: implicit,
		done: make(chan struct{}),
	}
	t.Cleanup(func() {
		if err := listener.Close(); err != nil && !strings.Contains(err.Error(), "use of closed") {
			t.Logf("closing the fake relay: %v", err)
		}
	})
	go relay.serveOne()
	return relay
}

func (r *tlsRelay) port() string {
	return strings.TrimPrefix(r.listener.Addr().String(), "127.0.0.1:")
}

func (r *tlsRelay) serveOne() {
	defer close(r.done)
	conn, err := r.listener.Accept()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()                    //nolint:errcheck // close error is irrelevant to the fake relay
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second)) //nolint:errcheck // a stuck test fails on its own

	session := &relaySession{relay: r, conn: conn}
	if r.implicit && !session.upgrade() {
		return
	}
	session.reader = bufio.NewReader(session.conn)
	if !session.reply("220 relay.test ESMTP") {
		return
	}
	for {
		line, rerr := session.reader.ReadString('\n')
		if rerr != nil || !session.handle(strings.ToUpper(strings.TrimSpace(line))) {
			return
		}
	}
}

// relaySession is one client connection to a tlsRelay.
type relaySession struct {
	relay     *tlsRelay
	conn      net.Conn
	reader    *bufio.Reader
	encrypted bool
}

func (s *relaySession) reply(line string) bool {
	_, err := s.conn.Write([]byte(line + "\r\n"))
	return err == nil
}

// upgrade switches the connection to TLS as the server side.
func (s *relaySession) upgrade() bool {
	tlsConn := tls.Server(s.conn, s.relay.config)
	if tlsConn.Handshake() != nil {
		return false
	}
	s.conn, s.encrypted, s.reader = tlsConn, true, bufio.NewReader(tlsConn)
	return true
}

// handle answers one command; false ends the session.
func (s *relaySession) handle(cmd string) bool {
	switch {
	case strings.HasPrefix(cmd, "EHLO"):
		if s.relay.offerSTARTTLS && !s.encrypted {
			return s.reply("250-relay.test") && s.reply("250 STARTTLS")
		}
		return s.reply("250 relay.test")
	case strings.HasPrefix(cmd, "STARTTLS"):
		return s.reply("220 ready") && s.upgrade()
	case strings.HasPrefix(cmd, "MAIL"):
		s.relay.record(func(r *tlsRelay) { r.mailSeen, r.tlsAtMail = true, s.encrypted })
		return s.reply("250 ok")
	case strings.HasPrefix(cmd, "DATA"):
		if !s.reply("354 go ahead") || !readData(s.reader) {
			return false
		}
		s.relay.record(func(r *tlsRelay) { r.accepted = true })
		return s.reply("250 queued")
	case strings.HasPrefix(cmd, "QUIT"):
		s.reply("221 bye")
		return false
	default: // RCPT, RSET, NOOP
		return s.reply("250 ok")
	}
}

// record updates the relay's observations under its lock.
func (r *tlsRelay) record(update func(*tlsRelay)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	update(r)
}

// readData consumes a DATA body up to its terminating dot line.
func readData(reader *bufio.Reader) bool {
	for {
		body, err := reader.ReadString('\n')
		if err != nil {
			return false
		}
		if body == ".\r\n" {
			return true
		}
	}
}

// outcome waits for the session to end.
func (r *tlsRelay) outcome() (mailSeen, tlsAtMail, accepted bool) {
	<-r.done
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mailSeen, r.tlsAtMail, r.accepted
}

// sendThroughTLSRelay sends one message to the relay in the given mode.
func sendThroughTLSRelay(t *testing.T, relay *tlsRelay, tlsMode string) error {
	t.Helper()
	provider, err := NewSMTPEmailProvider(SMTPSpec{Host: "127.0.0.1", Port: relay.port(), TLSMode: tlsMode})
	require.NoError(t, err)
	return provider.SendEmail(context.Background(), &external.OutgoingMessage{
		Message: gomail.NewEmailMessage("from@example.test", []string{"to@example.test"}, "Subject", "Body"),
	})
}

func TestSMTPEmailProvider_TLSModes(t *testing.T) {
	tests := []struct {
		name          string
		tlsMode       string
		offerSTARTTLS bool
		implicit      bool
		wantErr       error
		wantTLS       bool
	}{
		{name: "starttls mode upgrades when offered", tlsMode: SMTPTLSModeSTARTTLS, offerSTARTTLS: true, wantTLS: true},
		{name: "starttls mode fails closed when not offered", tlsMode: SMTPTLSModeSTARTTLS, wantErr: errSMTPNoStartTLS},
		{name: "opportunistic mode upgrades when offered", tlsMode: SMTPTLSModeOpportunistic, offerSTARTTLS: true, wantTLS: true},
		{name: "opportunistic mode sends in clear text when not offered", tlsMode: SMTPTLSModeOpportunistic},
		{name: "empty mode is opportunistic", tlsMode: "", offerSTARTTLS: true, wantTLS: true},
		{name: "empty mode sends in clear text when not offered", tlsMode: ""},
		{name: "implicit mode speaks TLS from the first byte", tlsMode: SMTPTLSModeImplicit, implicit: true, wantTLS: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			relay := startTLSRelay(t, tt.offerSTARTTLS, tt.implicit)

			err := sendThroughTLSRelay(t, relay, tt.tlsMode)
			mailSeen, tlsAtMail, accepted := relay.outcome()

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.False(t, mailSeen, "no MAIL FROM may be written when the send fails closed")
				assert.False(t, accepted, "no message bytes may be written when the send fails closed")
				return
			}
			require.NoError(t, err)
			assert.True(t, accepted)
			assert.Equal(t, tt.wantTLS, tlsAtMail, "whether the envelope went over TLS")
		})
	}
}

// Implicit TLS verifies the certificate against the host: a server whose
// certificate the transport does not trust gets nothing.
func TestSMTPEmailProvider_ImplicitTLSVerifiesTheCertificate(t *testing.T) {
	cert, _ := testCertificate(t)
	_, otherPool := testCertificate(t)
	trustTestCertificate(t, otherPool)
	relay := startTLSRelayWith(t, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, false, true)

	err := sendThroughTLSRelay(t, relay, SMTPTLSModeImplicit)
	mailSeen, _, accepted := relay.outcome()

	var unknownAuthority x509.UnknownAuthorityError
	require.ErrorAs(t, err, &unknownAuthority)
	assert.False(t, mailSeen)
	assert.False(t, accepted)
}

// Neither TLS path accepts a protocol older than TLS 1.2.
func TestSMTPEmailProvider_TLSRefusesOldProtocols(t *testing.T) {
	for _, tt := range []struct {
		name          string
		tlsMode       string
		offerSTARTTLS bool
		implicit      bool
	}{
		{name: "implicit", tlsMode: SMTPTLSModeImplicit, implicit: true},
		{name: "starttls", tlsMode: SMTPTLSModeSTARTTLS, offerSTARTTLS: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cert, pool := testCertificate(t)
			trustTestCertificate(t, pool)
			relay := startTLSRelayWith(t, &tls.Config{
				Certificates: []tls.Certificate{cert},
				MinVersion:   tls.VersionTLS10,
				MaxVersion:   tls.VersionTLS11, //nolint:gosec // the point of the test: an outdated server
			}, tt.offerSTARTTLS, tt.implicit)

			err := sendThroughTLSRelay(t, relay, tt.tlsMode)
			mailSeen, _, accepted := relay.outcome()

			require.Error(t, err)
			assert.False(t, mailSeen)
			assert.False(t, accepted)
		})
	}
}
