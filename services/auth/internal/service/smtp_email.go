package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

type SMTPEmailConfig struct {
	Host     string
	Port     string
	Username string
	Password string
	From     string
	Timeout  time.Duration
}

type SMTPEmailSender struct {
	config  SMTPEmailConfig
	rootCAs *x509.CertPool
}

func NewSMTPEmailSender(config SMTPEmailConfig) (*SMTPEmailSender, error) {
	port, err := strconv.Atoi(config.Port)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("SMTP port must be between 1 and 65535")
	}
	if strings.TrimSpace(config.Host) == "" || !validVerificationEmail(config.From) {
		return nil, fmt.Errorf("SMTP host and a valid sender address are required")
	}
	if (config.Username == "") != (config.Password == "") {
		return nil, fmt.Errorf("SMTP username and password must be configured together")
	}
	if config.Timeout <= 0 {
		return nil, fmt.Errorf("SMTP timeout must be positive")
	}
	return &SMTPEmailSender{config: config}, nil
}

func (s *SMTPEmailSender) SendVerificationCode(
	ctx context.Context,
	recipient string,
	code string,
	ttl time.Duration,
) error {
	if !validVerificationEmail(recipient) {
		return fmt.Errorf("invalid verification email address")
	}
	from, err := mail.ParseAddress(s.config.From)
	if err != nil {
		return fmt.Errorf("parse SMTP sender address: %w", err)
	}
	to, err := mail.ParseAddress(recipient)
	if err != nil {
		return fmt.Errorf("parse verification email address: %w", err)
	}

	dialer := &net.Dialer{Timeout: s.config.Timeout}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(s.config.Host, s.config.Port))
	if err != nil {
		return fmt.Errorf("connect to SMTP server: %w", err)
	}
	defer conn.Close()
	deadline := time.Now().Add(s.config.Timeout)
	if contextDeadline, ok := ctx.Deadline(); ok && contextDeadline.Before(deadline) {
		deadline = contextDeadline
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return fmt.Errorf("set SMTP deadline: %w", err)
	}

	client, err := smtp.NewClient(conn, s.config.Host)
	if err != nil {
		return fmt.Errorf("initialize SMTP client: %w", err)
	}
	defer client.Close()

	if ok, _ := client.Extension("STARTTLS"); !ok {
		return fmt.Errorf("SMTP server does not support STARTTLS")
	}
	if err := client.StartTLS(&tls.Config{
		ServerName: s.config.Host,
		MinVersion: tls.VersionTLS12,
		RootCAs:    s.rootCAs,
	}); err != nil {
		return fmt.Errorf("start SMTP TLS: %w", err)
	}
	if s.config.Username != "" {
		auth := smtp.PlainAuth("", s.config.Username, s.config.Password, s.config.Host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("authenticate with SMTP server: %w", err)
		}
	}
	if err := client.Mail(from.Address); err != nil {
		return fmt.Errorf("set SMTP sender: %w", err)
	}
	if err := client.Rcpt(to.Address); err != nil {
		return fmt.Errorf("set SMTP recipient: %w", err)
	}
	message, err := client.Data()
	if err != nil {
		return fmt.Errorf("start SMTP message: %w", err)
	}
	if _, err := io.WriteString(message, verificationEmailBody(from.Address, to.Address, code, ttl)); err != nil {
		_ = message.Close()
		return fmt.Errorf("write SMTP message: %w", err)
	}
	if err := message.Close(); err != nil {
		return fmt.Errorf("deliver verification email: %w", err)
	}
	return nil
}

func verificationEmailBody(from, to, code string, ttl time.Duration) string {
	minutes := int((ttl + time.Minute - 1) / time.Minute)
	return fmt.Sprintf(
		"From: %s\r\nTo: %s\r\nSubject: TradeCore email verification\r\n"+
			"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n"+
			"Your TradeCore email verification code is %s.\r\n"+
			"It expires in %d minutes. If you did not request this, you can ignore this message.\r\n",
		from,
		to,
		code,
		minutes,
	)
}
