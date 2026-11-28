package service

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"
)

type localSMTPResult struct {
	message   string
	authValid bool
	err       error
}

func TestSMTPEmailSenderUsesSTARTTLSAndSendsMessage(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	certificate, rootCAs, err := localSMTPCertificate()
	if err != nil {
		t.Fatal(err)
	}
	serverResult := make(chan localSMTPResult, 1)
	go func() {
		serverResult <- serveLocalSMTP(listener, certificate)
	}()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	sender, err := NewSMTPEmailSender(SMTPEmailConfig{
		Host:     "127.0.0.1",
		Port:     port,
		Username: "test-sender",
		Password: "test-only-password",
		From:     "sender@example.com",
		Timeout:  3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	sender.rootCAs = rootCAs

	if err := sender.SendVerificationCode(context.Background(), "recipient@example.com", "004271", 10*time.Minute); err != nil {
		t.Fatalf("SendVerificationCode: %v", err)
	}
	received := <-serverResult
	if received.err != nil {
		t.Fatalf("local SMTP server: %v", received.err)
	}
	if !received.authValid {
		t.Fatal("SMTP sender did not authenticate with the configured test credentials")
	}
	for _, expected := range []string{
		"From: sender@example.com\r\n",
		"To: recipient@example.com\r\n",
		"Subject: TradeCore email verification\r\n",
		"004271",
	} {
		if !strings.Contains(received.message, expected) {
			t.Fatalf("SMTP message missing %q", expected)
		}
	}
}

func localSMTPCertificate() (tls.Certificate, *x509.CertPool, error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	now := time.Now()
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		return tls.Certificate{}, nil, err
	}

	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	serverTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(2),
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(time.Hour),
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTemplate, ca, &serverKey.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	privateKey, err := x509.MarshalPKCS8PrivateKey(serverKey)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateKey})
	certificate, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	rootCAs := x509.NewCertPool()
	rootCAs.AddCert(ca)
	return certificate, rootCAs, nil
}

func serveLocalSMTP(listener net.Listener, certificate tls.Certificate) (result localSMTPResult) {
	conn, err := listener.Accept()
	if err != nil {
		result.err = err
		return result
	}
	defer conn.Close()
	reader := bufio.NewReader(conn)
	if _, err := io.WriteString(conn, "220 localhost ESMTP\r\n"); err != nil {
		result.err = err
		return result
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			result.err = err
			return result
		}
		command := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(command, "EHLO "):
			_, err = io.WriteString(conn, "250-localhost\r\n250-STARTTLS\r\n250 AUTH PLAIN\r\n")
		case command == "STARTTLS":
			if _, err = io.WriteString(conn, "220 Ready to start TLS\r\n"); err != nil {
				result.err = err
				return result
			}
			tlsConn := tls.Server(conn, &tls.Config{
				Certificates: []tls.Certificate{certificate},
				MinVersion:   tls.VersionTLS12,
			})
			if err = tlsConn.Handshake(); err != nil {
				result.err = err
				return result
			}
			conn = tlsConn
			reader = bufio.NewReader(conn)
		case strings.HasPrefix(command, "AUTH PLAIN "):
			encoded := strings.TrimSpace(line[len("AUTH PLAIN "):])
			decoded, decodeErr := base64.StdEncoding.DecodeString(encoded)
			if decodeErr != nil {
				result.err = decodeErr
				return result
			}
			result.authValid = string(decoded) == "\x00test-sender\x00test-only-password"
			if result.authValid {
				_, err = io.WriteString(conn, "235 2.7.0 Authentication successful\r\n")
			} else {
				_, err = io.WriteString(conn, "535 5.7.8 Authentication failed\r\n")
			}
		case strings.HasPrefix(command, "MAIL FROM:"), strings.HasPrefix(command, "RCPT TO:"):
			_, err = io.WriteString(conn, "250 OK\r\n")
		case command == "DATA":
			if _, err = io.WriteString(conn, "354 End data with <CR><LF>.<CR><LF>\r\n"); err != nil {
				result.err = err
				return result
			}
			var message strings.Builder
			for {
				line, err = reader.ReadString('\n')
				if err != nil {
					result.err = err
					return result
				}
				if line == ".\r\n" {
					break
				}
				message.WriteString(line)
			}
			result.message = message.String()
			_, err = io.WriteString(conn, "250 2.0.0 Message accepted\r\n")
			if err == nil {
				return result
			}
		default:
			result.err = fmt.Errorf("unexpected SMTP command: %s", command)
			return result
		}
		if err != nil {
			result.err = err
			return result
		}
	}
}

func TestSMTPConfigRequiresMatchingAuthenticationSettings(t *testing.T) {
	_, err := NewSMTPEmailSender(SMTPEmailConfig{
		Host:     "smtp.gmail.com",
		Port:     "587",
		From:     "sender@example.com",
		Timeout:  time.Second,
		Username: "sender@example.com",
	})
	if err == nil {
		t.Fatal("expected an error when SMTP username has no password")
	}
}
