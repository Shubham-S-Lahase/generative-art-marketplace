package email

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"testing"
)

func TestBuildPasswordResetURL(t *testing.T) {
	got, err := BuildPasswordResetURL("https://example.test/app/", "a+b/c?")
	if err != nil {
		t.Fatalf("BuildPasswordResetURL returned error: %v", err)
	}

	parsed, err := url.Parse(got)
	if err != nil {
		t.Fatalf("url.Parse returned error: %v", err)
	}
	if parsed.Path != "/app/reset-password" {
		t.Fatalf("unexpected reset path: %q", parsed.Path)
	}

	fragment, err := url.ParseQuery(parsed.Fragment)
	if err != nil {
		t.Fatalf("url.ParseQuery returned error: %v", err)
	}
	if token := fragment.Get("token"); token != "a+b/c?" {
		t.Fatalf("reset token was not preserved: %q", token)
	}
}

func TestBuildPasswordResetURLRejectsNonHTTPURL(t *testing.T) {
	if _, err := BuildPasswordResetURL("javascript://example.test", "token"); err == nil {
		t.Fatal("expected invalid frontend URL error")
	}
}

func TestPasswordResetMailerSendsMessageToLocalSMTP(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen returned error: %v", err)
	}
	defer listener.Close()

	messageChannel := make(chan string, 1)
	errorChannel := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			errorChannel <- err
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		writer := bufio.NewWriter(conn)
		writeResponse := func(response string) error {
			if _, err := fmt.Fprint(writer, response+"\r\n"); err != nil {
				return err
			}
			return writer.Flush()
		}

		if err := writeResponse("220 local SMTP"); err != nil {
			errorChannel <- err
			return
		}

		var message strings.Builder
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				errorChannel <- err
				return
			}
			command := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(command, "EHLO "), strings.HasPrefix(command, "HELO "):
				err = writeResponse("250 local SMTP")
			case strings.HasPrefix(command, "MAIL FROM:"), strings.HasPrefix(command, "RCPT TO:"):
				err = writeResponse("250 accepted")
			case command == "DATA":
				err = writeResponse("354 send message")
				if err == nil {
					for {
						line, err = reader.ReadString('\n')
						if err != nil {
							break
						}
						line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
						if line == "." {
							break
						}
						message.WriteString(strings.TrimPrefix(line, "."))
						message.WriteString("\n")
					}
					if err == nil {
						err = writeResponse("250 queued")
					}
				}
				if err == nil {
					messageChannel <- message.String()
					return
				}
			default:
				err = errors.New("unexpected SMTP command: " + command)
			}
			if err != nil {
				errorChannel <- err
				return
			}
		}
	}()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("net.SplitHostPort returned error: %v", err)
	}
	mailer := PasswordResetMailer{
		Host: "127.0.0.1",
		Port: port,
		From: "noreply@example.test",
	}
	if err := mailer.Send("user@example.test", "http://localhost:5173/reset-password#token=abc123"); err != nil {
		t.Fatalf("Send returned error: %v", err)
	}

	select {
	case message := <-messageChannel:
		if !strings.Contains(message, "To: <user@example.test>") ||
			!strings.Contains(message, "From: <noreply@example.test>") ||
			!strings.Contains(message, "http://localhost:5173/reset-password#token=abc123") {
			t.Fatalf("SMTP message did not contain expected reset details: %q", message)
		}
	case err := <-errorChannel:
		t.Fatalf("local SMTP server returned error: %v", err)
	}
}
