package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"time"
)

// Mailer verschickt Mails. Im CGI-Modus synchron innerhalb der Anfrage
// (bzw. nach der Antwort über Defer oder einen Lazy-Job).
type Mailer interface {
	// Send verschickt eine reine Text-Mail.
	Send(ctx context.Context, to, subject, body string) error
	// SendMessage verschickt Text mit Anhängen (ab Session 5.6).
	SendMessage(ctx context.Context, msg Message) error
}

// Message ist eine Text-Mail mit optionalen Anhängen.
type Message struct {
	To, Subject, Text string
	Attachments       []Attachment
}

// Attachment ist ein Dateianhang (z. B. PDF „Vertragsunterlagen“).
type Attachment struct {
	Name        string // Dateiname für den Empfänger
	ContentType string // z. B. application/pdf
	Data        []byte
}

// MailConfigured meldet, ob SMTP-Host und Absender gesetzt sind.
func MailConfigured(ctx context.Context, s Settings) (bool, error) {
	if s == nil {
		return false, nil
	}
	host, err := s.Get(ctx, KeySMTPHost)
	if err != nil {
		return false, err
	}
	from, err := s.Get(ctx, KeyMailFrom)
	if err != nil {
		return false, err
	}
	return host != "" && from != "", nil
}

// ErrMailNotConfigured: SMTP-Host oder Absender fehlen in den Settings.
var ErrMailNotConfigured = errors.New("mail: SMTP nicht eingerichtet")

// smtpTimeout begrenzt eine Mail; Mails mit PDF brauchen bei langsamem
// Upload mehrere Sekunden. Im CGI-Modus kürzt das Anfrage-Budget weiter.
const smtpTimeout = 20 * time.Second

// implicitTLSPort ist der Port mit TLS ab Verbindungsbeginn („SMTPS“,
// RFC 8314); alle anderen Ports verlangen STARTTLS. Variable nur für Tests.
var implicitTLSPort = "465"

// SMTPMailer liest die Zugangsdaten bei jedem Versand aus den Settings
// (mail.smtp.*) und verschlüsselt immer: Port 465 mit TLS ab Verbindungsbeginn,
// sonst STARTTLS – ohne TLS wird nichts gesendet, schon gar kein Passwort.
type SMTPMailer struct {
	Settings  Settings
	TLSConfig *tls.Config // nil = Systemzertifikate; Tests setzen RootCAs
}

func (m SMTPMailer) Send(ctx context.Context, to, subject, body string) error {
	return m.SendMessage(ctx, Message{To: to, Subject: subject, Text: body})
}

func (m SMTPMailer) SendMessage(ctx context.Context, msg Message) error {
	to := msg.To
	cfg := map[string]string{}
	for _, k := range []string{KeySMTPHost, KeySMTPPort, KeySMTPUser, KeySMTPPassword, KeyMailFrom} {
		v, err := m.Settings.Get(ctx, k)
		if err != nil {
			return err
		}
		cfg[k] = v
	}
	host, from := cfg[KeySMTPHost], cfg[KeyMailFrom]
	if host == "" || from == "" {
		return ErrMailNotConfigured
	}
	port := cfg[KeySMTPPort]
	if port == "" {
		port = "587"
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("mail: ungültiger Port")
	}
	fromAddr, err := mail.ParseAddress(from)
	if err != nil {
		return fmt.Errorf("mail: ungültiger Absender")
	}
	toAddr, err := mail.ParseAddress(to)
	if err != nil {
		return fmt.Errorf("mail: ungültiger Empfänger")
	}
	data, err := buildMessage(fromAddr, toAddr, msg)
	if err != nil {
		return err
	}

	deadline := time.Now().Add(smtpTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	tcfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if m.TLSConfig != nil {
		tcfg = m.TLSConfig.Clone()
		if tcfg.ServerName == "" {
			tcfg.ServerName = host
		}
	}
	dialer := net.Dialer{Deadline: deadline}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return fmt.Errorf("mail: verbinden: %w", err)
	}
	_ = conn.SetDeadline(deadline)
	implicit := port == implicitTLSPort
	if implicit {
		// Port 465: TLS ab dem ersten Byte (RFC 8314), kein STARTTLS.
		tc := tls.Client(conn, tcfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return fmt.Errorf("mail: TLS: %w", err)
		}
		conn = tc
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("mail: %w", err)
	}
	defer c.Close()

	if !implicit {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("mail: Server bietet kein STARTTLS an")
		}
		if err := c.StartTLS(tcfg); err != nil {
			return fmt.Errorf("mail: STARTTLS: %w", err)
		}
	}
	if user := cfg[KeySMTPUser]; user != "" {
		if err := c.Auth(smtp.PlainAuth("", user, cfg[KeySMTPPassword], host)); err != nil {
			return errors.New("mail: Anmeldung am SMTP-Server fehlgeschlagen") // Serverantwort kann Zugangsdaten spiegeln
		}
	}
	if err := c.Mail(fromAddr.Address); err != nil {
		return fmt.Errorf("mail: MAIL FROM: %w", err)
	}
	if err := c.Rcpt(toAddr.Address); err != nil {
		return fmt.Errorf("mail: RCPT TO: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("mail: DATA: %w", err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("mail: DATA: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mail: DATA: %w", err)
	}
	return c.Quit()
}

// buildMessage baut eine RFC-5322-Nachricht. Adressen kommen aus
// mail.ParseAddress (keine Header-Injektion), der Betreff wird kodiert, der
// Text quoted-printable (kein 8BITMIME nötig). Mit Anhängen wird daraus
// multipart/mixed, Anhänge base64 in 76-Zeichen-Zeilen.
func buildMessage(from, to *mail.Address, msg Message) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("From: " + from.String() + "\r\n")
	b.WriteString("To: " + to.String() + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", msg.Subject) + "\r\n")
	b.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	if len(msg.Attachments) == 0 {
		if err := writeTextPart(&b, msg.Text); err != nil {
			return nil, err
		}
		return b.Bytes(), nil
	}
	var rnd [12]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return nil, err
	}
	boundary := "stx-" + hex.EncodeToString(rnd[:])
	b.WriteString("Content-Type: multipart/mixed; boundary=\"" + boundary + "\"\r\n\r\n")
	b.WriteString("--" + boundary + "\r\n")
	if err := writeTextPart(&b, msg.Text); err != nil {
		return nil, err
	}
	for _, a := range msg.Attachments {
		ct := a.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		name := cleanAttachmentName(a.Name)
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", mime.FormatMediaType(ct, map[string]string{"name": name}))
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		h.Set("Content-Transfer-Encoding", "base64")
		b.WriteString("\r\n--" + boundary + "\r\n")
		for _, k := range []string{"Content-Type", "Content-Disposition", "Content-Transfer-Encoding"} {
			b.WriteString(k + ": " + h.Get(k) + "\r\n")
		}
		b.WriteString("\r\n")
		enc := base64.StdEncoding.EncodeToString(a.Data)
		for len(enc) > 76 {
			b.WriteString(enc[:76] + "\r\n")
			enc = enc[76:]
		}
		b.WriteString(enc + "\r\n")
	}
	b.WriteString("\r\n--" + boundary + "--\r\n")
	return b.Bytes(), nil
}

func writeTextPart(b *bytes.Buffer, text string) error {
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
	qp := quotedprintable.NewWriter(b)
	if _, err := qp.Write([]byte(text)); err != nil {
		return err
	}
	return qp.Close()
}

// cleanAttachmentName entfernt Pfad- und Steuerzeichen aus Dateinamen.
func cleanAttachmentName(n string) string {
	out := make([]rune, 0, len(n))
	for _, r := range n {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '"' {
			continue
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		return "anhang"
	}
	return string(out)
}
