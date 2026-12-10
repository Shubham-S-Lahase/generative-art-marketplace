package email

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type PasswordResetMailer struct {
	Host     string
	Port     string
	Username string
	Password string
	From     string
}

func BuildPasswordResetURL(frontendURL, token string) (string, error) {
	resetURL, err := url.Parse(frontendURL)
	if err != nil || (resetURL.Scheme != "http" && resetURL.Scheme != "https") || resetURL.Host == "" {
		return "", errors.New("invalid frontend URL")
	}

	resetURL.Path = strings.TrimRight(resetURL.Path, "/") + "/reset-password"
	resetURL.Fragment = "token=" + url.QueryEscape(token)
	return resetURL.String(), nil
}

func (m PasswordResetMailer) Send(to, resetURL string) error {
	fromAddress, err := mail.ParseAddress(m.From)
	if err != nil {
		return fmt.Errorf("invalid SMTP sender address: %w", err)
	}
	toAddress, err := mail.ParseAddress(to)
	if err != nil {
		return fmt.Errorf("invalid recipient address: %w", err)
	}
	if (m.Username == "") != (m.Password == "") {
		return errors.New("SMTP username and password must both be configured")
	}

	port, err := strconv.Atoi(m.Port)
	if err != nil || port < 1 || port > 65535 {
		return errors.New("invalid SMTP port")
	}
	address := net.JoinHostPort(m.Host, strconv.Itoa(port))

	conn, err := net.DialTimeout("tcp", address, 10*time.Second)
	if err != nil {
		return fmt.Errorf("connect to SMTP server: %w", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return fmt.Errorf("set SMTP deadline: %w", err)
	}

	client, err := smtp.NewClient(conn, m.Host)
	if err != nil {
		return fmt.Errorf("initialize SMTP client: %w", err)
	}
	defer client.Close()

	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(&tls.Config{ServerName: m.Host, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("start SMTP TLS: %w", err)
		}
	} else if !isLoopbackHost(m.Host) {
		return errors.New("SMTP server must support STARTTLS")
	}

	if m.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", m.Username, m.Password, m.Host)); err != nil {
			return fmt.Errorf("authenticate with SMTP server: %w", err)
		}
	}
	if err := client.Mail(fromAddress.Address); err != nil {
		return fmt.Errorf("set SMTP sender: %w", err)
	}
	if err := client.Rcpt(toAddress.Address); err != nil {
		return fmt.Errorf("set SMTP recipient: %w", err)
	}

	body, err := client.Data()
	if err != nil {
		return fmt.Errorf("start SMTP message: %w", err)
	}
	message := fmt.Sprintf(
		"To: %s\r\nFrom: %s\r\nSubject: Reset your password\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n"+
			"Use the following link to reset your password. This link expires in one hour.\r\n\r\n%s\r\n\r\n"+
			"If you did not request a password reset, you can ignore this email.\r\n",
		toAddress.String(), fromAddress.String(), resetURL,
	)
	if _, err := io.WriteString(body, message); err != nil {
		_ = body.Close()
		return fmt.Errorf("write SMTP message: %w", err)
	}
	if err := body.Close(); err != nil {
		return fmt.Errorf("send SMTP message: %w", err)
	}

	return nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
