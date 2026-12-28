// Package mailmessage parses raw RFC 822/MIME bytes into the metadata and
// bodies stored by the mailbox service. It is a pure parser: it never touches
// storage, HTTP or logging.
//
// The parser is deliberately tolerant. Only an unreadable top-level header
// returns an error; malformed bodies, transfer encodings or multipart
// structures keep the raw message and any fields parsed before the failure.
package mailmessage

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"strings"

	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/transform"
)

const (
	maxMIMEDepth      = 32
	snippetMaxRunes   = 200
	defaultAttachment = "application/octet-stream"
)

// Attachment is attachment metadata. The bytes stay in the raw MIME message.
type Attachment struct {
	Filename    string
	ContentType string
	Size        int64
}

// Parsed is the useful subset of an email. Address lists in To/Cc are
// normalized to lowercase local parts and domains and deduplicated within
// each header.
type Parsed struct {
	MessageID   string
	FromAddress string
	FromName    string
	To          []string
	Cc          []string
	Subject     string
	TextBody    string
	HTMLBody    string
	Snippet     string
	Headers     map[string][]string
	Attachments []Attachment
}

// Parse parses raw RFC 822 bytes. It returns an error only when the top-level
// headers themselves cannot be read; callers should still persist the raw
// bytes in that case only if their own contract says to reject it.
func Parse(raw []byte) (result Parsed, err error) {
	if len(raw) == 0 {
		return Parsed{}, errors.New("mailmessage: empty message")
	}
	message, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return Parsed{}, fmt.Errorf("mailmessage: read headers: %w", err)
	}

	result = Parsed{
		To:          []string{},
		Cc:          []string{},
		Headers:     copyHeaders(message.Header),
		Attachments: []Attachment{},
	}
	decoder := &mime.WordDecoder{CharsetReader: charsetReader}
	addressParser := &mail.AddressParser{WordDecoder: decoder}

	result.Subject = decodeWords(decoder, message.Header.Get("Subject"))
	result.MessageID = strings.TrimSpace(message.Header.Get("Message-Id"))
	if from := parseAddressList(addressParser, message.Header.Get("From")); len(from) > 0 {
		result.FromAddress = from[0].Address
		result.FromName = from[0].Name
	}
	result.To = normalizedAddresses(parseAddressList(addressParser, message.Header.Get("To")))
	result.Cc = normalizedAddresses(parseAddressList(addressParser, message.Header.Get("Cc")))

	collector := &bodyCollector{out: &result, decoder: decoder}
	func() {
		// The standard MIME parsers are not expected to panic, but this runs on
		// untrusted mail. A panic in a nested body leaves the already parsed
		// header fields (and the raw message held by the caller) intact.
		defer func() { _ = recover() }()
		collector.collect(
			message.Header.Get("Content-Type"),
			message.Header.Get("Content-Disposition"),
			message.Header.Get("Content-Transfer-Encoding"),
			message.Body,
			0,
		)
	}()
	result.Snippet = snippet(result.TextBody, result.HTMLBody)
	return result, nil
}

type bodyCollector struct {
	out     *Parsed
	decoder *mime.WordDecoder
}

func (c *bodyCollector) collect(contentTypeHeader, dispositionHeader, transferEncoding string, body io.Reader, depth int) {
	if depth > maxMIMEDepth {
		return
	}
	mediaType, params, hasContentType := parseContentType(contentTypeHeader)
	disposition, dispositionParams, _ := mime.ParseMediaType(strings.TrimSpace(dispositionHeader))
	disposition = strings.ToLower(strings.TrimSpace(disposition))

	filename := ""
	if dispositionParams != nil {
		filename = dispositionParams["filename"]
	}
	if filename == "" && params != nil {
		filename = params["name"]
	}
	filename = decodeWords(c.decoder, filename)

	if disposition == "attachment" || filename != "" {
		c.addAttachment(mediaType, hasContentType, filename, transferEncoding, body)
		return
	}

	if strings.HasPrefix(mediaType, "multipart/") {
		boundary := params["boundary"]
		if boundary == "" {
			return
		}
		reader := multipart.NewReader(decodeTransferEncoding(transferEncoding, body), boundary)
		for {
			part, partErr := reader.NextPart()
			if partErr != nil {
				// io.EOF ends the multipart body; any other error is malformed
				// input, so keep what was parsed and stop reading this part.
				return
			}
			c.collect(
				part.Header.Get("Content-Type"),
				part.Header.Get("Content-Disposition"),
				part.Header.Get("Content-Transfer-Encoding"),
				part,
				depth+1,
			)
		}
	}

	if mediaType == "text/plain" || mediaType == "text/html" {
		data, _ := io.ReadAll(decodeTransferEncoding(transferEncoding, body))
		text := decodeCharset(data, params["charset"])
		if mediaType == "text/plain" {
			if c.out.TextBody == "" {
				c.out.TextBody = text
			}
			return
		}
		if c.out.HTMLBody == "" {
			c.out.HTMLBody = text
		}
		return
	}

	c.addAttachment(mediaType, hasContentType, filename, transferEncoding, body)
}

func (c *bodyCollector) addAttachment(mediaType string, hasContentType bool, filename, transferEncoding string, body io.Reader) {
	contentType := mediaType
	if !hasContentType || contentType == "" {
		contentType = defaultAttachment
	}
	size, _ := io.Copy(io.Discard, decodeTransferEncoding(transferEncoding, body))
	c.out.Attachments = append(c.out.Attachments, Attachment{
		Filename:    filename,
		ContentType: contentType,
		Size:        size,
	})
}

func parseContentType(header string) (mediaType string, params map[string]string, present bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		// RFC 2045: a missing Content-Type defaults to text/plain.
		return "text/plain", nil, false
	}
	mediaType, params, err := mime.ParseMediaType(header)
	if err == nil {
		return strings.ToLower(mediaType), params, true
	}
	// Tolerate malformed parameters (for example a broken charset) by using
	// the media type token when it still looks like type/subtype.
	token := header
	if i := strings.IndexByte(header, ';'); i >= 0 {
		token = header[:i]
	}
	token = strings.ToLower(strings.TrimSpace(token))
	if token != "" && strings.Contains(token, "/") {
		return token, nil, true
	}
	return defaultAttachment, nil, true
}

func decodeTransferEncoding(encoding string, body io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, body)
	case "quoted-printable":
		// multipart.Reader.NextPart already hides this header and decodes the
		// body, so this branch only handles top-level/raw parts.
		return quotedprintable.NewReader(body)
	default:
		return body
	}
}

func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	label := strings.ToLower(strings.TrimSpace(charset))
	if label == "" || label == "utf-8" || label == "utf8" || label == "us-ascii" || label == "ascii" {
		return input, nil
	}
	encoding, err := htmlindex.Get(label)
	if err != nil {
		// Keep the bytes rather than losing the header when a sender uses an
		// unfamiliar label. The JSON encoder replaces invalid UTF-8 on output.
		return input, nil
	}
	return transform.NewReader(input, encoding.NewDecoder()), nil
}

func decodeCharset(data []byte, charset string) string {
	label := strings.ToLower(strings.TrimSpace(charset))
	if label == "" || label == "utf-8" || label == "utf8" || label == "us-ascii" || label == "ascii" {
		return string(data)
	}
	encoding, err := htmlindex.Get(label)
	if err != nil {
		return string(data)
	}
	decoded, _, err := transform.Bytes(encoding.NewDecoder(), data)
	if err != nil {
		return string(data)
	}
	return string(decoded)
}

func decodeWords(decoder *mime.WordDecoder, value string) string {
	if value == "" || decoder == nil {
		return value
	}
	decoded, err := decoder.DecodeHeader(value)
	if err != nil {
		return value
	}
	return decoded
}

func parseAddressList(parser *mail.AddressParser, header string) []*mail.Address {
	header = strings.TrimSpace(header)
	if header == "" {
		return nil
	}
	addresses, err := parser.ParseList(header)
	if err != nil {
		// A malformed list is not used for delivery. The message is still
		// accepted and its raw MIME is preserved by the caller.
		return nil
	}
	return addresses
}

func normalizedAddresses(addresses []*mail.Address) []string {
	out := []string{}
	seen := make(map[string]struct{}, len(addresses))
	for _, address := range addresses {
		if address == nil {
			continue
		}
		normalized := normalizeAddress(address.Address)
		if normalized == "" {
			continue
		}
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	return out
}

func normalizeAddress(address string) string {
	address = strings.TrimSpace(address)
	if address == "" {
		return ""
	}
	at := strings.LastIndexByte(address, '@')
	if at < 0 {
		return strings.ToLower(address)
	}
	return strings.ToLower(address[:at]) + "@" + strings.ToLower(address[at+1:])
}

func copyHeaders(header mail.Header) map[string][]string {
	out := make(map[string][]string, len(header))
	for key, values := range header {
		copied := make([]string, len(values))
		copy(copied, values)
		out[key] = copied
	}
	return out
}

var (
	snippetScriptStyle = regexp.MustCompile(`(?is)<(script|style)\b[^>]*>.*?</\s*(script|style)\s*>`)
	snippetTag         = regexp.MustCompile(`(?is)<[^>]*>`)
	snippetSpace       = regexp.MustCompile(`\s+`)
)

func snippet(textBody, htmlBody string) string {
	source := strings.TrimSpace(textBody)
	if source == "" {
		source = htmlBody
		if source != "" {
			source = snippetScriptStyle.ReplaceAllString(source, " ")
			source = snippetTag.ReplaceAllString(source, " ")
			source = html.UnescapeString(source)
		}
	}
	source = snippetSpace.ReplaceAllString(source, " ")
	source = strings.TrimSpace(source)
	runes := []rune(source)
	if len(runes) > snippetMaxRunes {
		return string(runes[:snippetMaxRunes])
	}
	return source
}
