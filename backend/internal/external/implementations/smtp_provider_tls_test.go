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

	encrypted := false
	if r.implicit {
		tlsConn := tls.Server(conn, r.config)
		if tlsConn.Handshake() != nil {
			return
		}
		conn, encrypted = tlsConn, true
	}
	reader := bufio.NewReader(conn)
	reply := func(line string) bool {
		_, werr := conn.Write([]byte(line + "\r\n"))
		return werr == nil
	}
	if !reply("220 relay.test ESMTP") {
		return
	}
	for {
		line, rerr := reader.ReadString('\n')
		if rerr != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"):
			if r.offerSTARTTLS && !encrypted {
				if !reply("250-relay.test") || !reply("250 STARTTLS") {
					return
				}
				continue
			}
			if !reply("250 relay.test") {
				return
			}
		case strings.HasPrefix(cmd, "STARTTLS"):
			if !reply("220 ready") {
				return
			}
			tlsConn := tls.Server(conn, r.config)
			if tlsConn.Handshake() != nil {
				return
			}
			conn, encrypted, reader = tlsConn, true, bufio.NewReader(tlsConn)
		case strings.HasPrefix(cmd, "MAIL"):
			r.mu.Lock()
			r.mailSeen, r.tlsAtMail = true, encrypted
			r.mu.Unlock()
			if !reply("250 ok") {
				return
			}
		case strings.HasPrefix(cmd, "DATA"):
			if !reply("354 go ahead") || !readData(reader) {
				return
			}
			r.mu.Lock()
			r.accepted = true
			r.mu.Unlock()
			if !reply("250 queued") {
				return
			}
		case strings.HasPrefix(cmd, "QUIT"):
			reply("221 bye")
			return
		default: // RCPT, RSET, NOOP
			if !reply("250 ok") {
				return
			}
		}
	}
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
