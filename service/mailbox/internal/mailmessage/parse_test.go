package mailmessage

import (
	"encoding/base64"
	"mime"
	"reflect"
	"strings"
	"testing"
)

func TestParsePlainTextEncodedHeadersAndRecipients(t *testing.T) {
	subject := mime.QEncoding.Encode("utf-8", "验证码 123456")
	fromName := mime.QEncoding.Encode("utf-8", "发件人")
	raw := strings.Join([]string{
		"From: " + fromName + " <Sender@Example.COM>",
		"To: CLink-Test@AGTIM.XYZ, Other@Example.COM",
		"Cc: CLink-Test@AGTIM.XYZ",
		"Subject: " + subject,
		"Message-ID: <abc@example.com>",
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: quoted-printable",
		"",
		"hello=20world=0D=0Aline2",
	}, "\r\n")

	parsed, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.Subject != "验证码 123456" {
		t.Errorf("Subject = %q", parsed.Subject)
	}
	if parsed.FromName != "发件人" || parsed.FromAddress != "Sender@Example.COM" {
		t.Errorf("From = %q <%q>", parsed.FromName, parsed.FromAddress)
	}
	if want := []string{"clink-test@agtim.xyz", "other@example.com"}; !reflect.DeepEqual(parsed.To, want) {
		t.Errorf("To = %#v, want %#v", parsed.To, want)
	}
	if want := []string{"clink-test@agtim.xyz"}; !reflect.DeepEqual(parsed.Cc, want) {
		t.Errorf("Cc = %#v, want %#v", parsed.Cc, want)
	}
	if parsed.MessageID != "<abc@example.com>" {
		t.Errorf("MessageID = %q", parsed.MessageID)
	}
	if parsed.TextBody != "hello world\r\nline2" {
		t.Errorf("TextBody = %q", parsed.TextBody)
	}
	if parsed.Snippet != "hello world line2" {
		t.Errorf("Snippet = %q", parsed.Snippet)
	}
	values, ok := parsed.Headers["Subject"]
	if !ok || len(values) == 0 || values[0] != subject {
		t.Errorf("raw Subject header = %#v", values)
	}
}

func TestParseMultipartAlternativeBase64AndQuotedPrintable(t *testing.T) {
	const boundary = "alt-boundary"
	html := "<html><body><p>Hello <b>HTML</b></p></body></html>"
	htmlBase64 := base64.StdEncoding.EncodeToString([]byte(html))
	raw := strings.Join([]string{
		"From: sender@example.com",
		"To: clink-test@agtim.xyz",
		"Subject: alternative",
		"MIME-Version: 1.0",
		`Content-Type: multipart/alternative; boundary="alt-boundary"`,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: quoted-printable",
		"",
		"plain=20text",
		"--" + boundary,
		"Content-Type: text/html; charset=utf-8",
		"Content-Transfer-Encoding: base64",
		"",
		htmlBase64,
		"--" + boundary + "--",
		"",
	}, "\r\n")

	parsed, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.TextBody != "plain text" {
		t.Errorf("TextBody = %q", parsed.TextBody)
	}
	if parsed.HTMLBody != html {
		t.Errorf("HTMLBody = %q", parsed.HTMLBody)
	}
	if parsed.Snippet != "plain text" {
		t.Errorf("Snippet = %q", parsed.Snippet)
	}
	if len(parsed.Attachments) != 0 {
		t.Errorf("Attachments = %#v, want none", parsed.Attachments)
	}
}

func TestParseMixedTextHTMLAndAttachmentMetadata(t *testing.T) {
	const boundary = "mixed-boundary"
	bodyText := "Body text"
	pdf := []byte("%PDF-1.4\nfake test attachment\n")
	pdfBase64 := base64.StdEncoding.EncodeToString(pdf)
	encodedFilename := mime.QEncoding.Encode("utf-8", "报告.txt")
	raw := strings.Join([]string{
		"From: Sender <sender@example.com>",
		"To: clink-test@agtim.xyz",
		"Subject: with attachments",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="mixed-boundary"`,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString([]byte(bodyText)),
		"--" + boundary,
		`Content-Type: application/pdf; name="report.pdf"`,
		`Content-Disposition: attachment; filename="report.pdf"`,
		"Content-Transfer-Encoding: base64",
		"",
		pdfBase64,
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		`Content-Disposition: attachment; filename="` + encodedFilename + `"`,
		"",
		"notes",
		"--" + boundary,
		"Content-Type: application/octet-stream",
		"Content-Disposition: attachment; filename*=utf-8''%E6%97%A5%E5%BF%97.log",
		"",
		"logdata",
		"--" + boundary + "--",
		"",
	}, "\r\n")

	parsed, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.TextBody != bodyText {
		t.Errorf("TextBody = %q", parsed.TextBody)
	}
	if parsed.HTMLBody != "" {
		t.Errorf("HTMLBody = %q, want empty", parsed.HTMLBody)
	}
	want := []Attachment{
		{Filename: "report.pdf", ContentType: "application/pdf", Size: int64(len(pdf))},
		{Filename: "报告.txt", ContentType: "text/plain", Size: int64(len("notes"))},
		{Filename: "日志.log", ContentType: "application/octet-stream", Size: int64(len("logdata"))},
	}
	if !reflect.DeepEqual(parsed.Attachments, want) {
		t.Errorf("Attachments = %#v, want %#v", parsed.Attachments, want)
	}
	if strings.Contains(parsed.TextBody, "%PDF") || strings.Contains(parsed.TextBody, "notes") {
		t.Errorf("attachment bytes leaked into TextBody: %q", parsed.TextBody)
	}
}

func TestParseHTMLOnlySnippetStripsTags(t *testing.T) {
	raw := strings.Join([]string{
		"From: sender@example.com",
		"To: clink-test@agtim.xyz",
		"Subject: html only",
		"Content-Type: text/html; charset=utf-8",
		"",
		"<html><head><style>.x{color:red}</style><script>alert('x')</script></head>" +
			"<body><p>Hello &amp; <b>world</b></p></body></html>",
	}, "\r\n")
	parsed, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.TextBody != "" {
		t.Errorf("TextBody = %q, want empty", parsed.TextBody)
	}
	if parsed.HTMLBody == "" {
		t.Error("HTMLBody is empty")
	}
	if parsed.Snippet != "Hello & world" {
		t.Errorf("Snippet = %q, want %q", parsed.Snippet, "Hello & world")
	}
}

func TestParseCharsetBodyAndEncodedWord(t *testing.T) {
	raw := append([]byte("From: sender@example.com\r\n"+
		"To: clink-test@agtim.xyz\r\n"+
		"Subject: =?iso-8859-1?Q?caf=E9?=\r\n"+
		"Content-Type: text/plain; charset=iso-8859-1\r\n"+
		"\r\n"+
		"caf"), 0xe9)
	parsed, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.Subject != "café" {
		t.Errorf("Subject = %q, want café", parsed.Subject)
	}
	if parsed.TextBody != "café" {
		t.Errorf("TextBody = %q, want café", parsed.TextBody)
	}
}

func TestParseMalformedBodyKeepsHeaders(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{
			name: "invalid base64 body",
			raw: "From: sender@example.com\r\nSubject: still here\r\n" +
				"Content-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\n!!!!",
		},
		{
			name: "broken multipart",
			raw: "From: sender@example.com\r\nSubject: still here\r\n" +
				"Content-Type: multipart/mixed; boundary=missing\r\n\r\nnot really multipart",
		},
		{
			name: "missing boundary parameter",
			raw: "From: sender@example.com\r\nSubject: still here\r\n" +
				"Content-Type: multipart/alternative\r\n\r\nbody",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := Parse([]byte(tc.raw))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if parsed.Subject != "still here" {
				t.Errorf("Subject = %q", parsed.Subject)
			}
			if parsed.FromAddress != "sender@example.com" {
				t.Errorf("FromAddress = %q", parsed.FromAddress)
			}
			if parsed.To == nil || parsed.Cc == nil || parsed.Headers == nil || parsed.Attachments == nil {
				t.Errorf("parsed slices/maps must be non-nil: %#v", parsed)
			}
		})
	}
}

func TestParseUnreadableHeaders(t *testing.T) {
	if _, err := Parse([]byte("not a valid header line\r\n\r\nbody")); err == nil {
		t.Fatal("expected an error for unreadable headers")
	}
	if _, err := Parse(nil); err == nil {
		t.Fatal("expected an error for an empty message")
	}
}

func TestSnippetTruncatesByRunes(t *testing.T) {
	got := snippet(strings.Repeat("界", snippetMaxRunes+5), "")
	if runes := []rune(got); len(runes) != snippetMaxRunes {
		t.Fatalf("snippet rune length = %d, want %d", len(runes), snippetMaxRunes)
	}
}
