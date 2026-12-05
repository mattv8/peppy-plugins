// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/mattv8/peppy/services/connector/bridge/network"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// Media bounds. The host caps every media object at 32 MiB; chunks stay at 512 KiB.
const (
	maxMediaBytes    = 32 << 20
	mediaChunkSize   = 512 << 10
	defaultMediaType = "application/octet-stream"
)

// Errors returned by FetchMedia. Each one names the failed rule.
var (
	ErrTooLarge       = errors.New("whatsapp network: media too large")
	ErrMediaNotFound  = errors.New("whatsapp network: media not found")
	ErrUnknownAccount = errors.New("whatsapp network: unknown account")
)

// downloadable is a media message the client can download and the account store can keep.
type downloadable interface {
	proto.Message
	whatsmeow.DownloadableMessage
	GetFileLength() uint64
}

// mediaItem is one media attachment of a message, read from the message body.
type mediaItem struct {
	kind     string
	mime     string
	fileName string
	caption  string
	size     uint64
	dl       downloadable
}

// mediaOf returns the media of a message, if it carries one.
func mediaOf(msg *waE2E.Message) (mediaItem, bool) {
	switch {
	case msg.GetImageMessage() != nil:
		m := msg.GetImageMessage()
		return mediaItem{kind: "image", mime: m.GetMimetype(), caption: m.GetCaption(), size: m.GetFileLength(), dl: m}, true
	case msg.GetVideoMessage() != nil:
		m := msg.GetVideoMessage()
		return mediaItem{kind: "video", mime: m.GetMimetype(), caption: m.GetCaption(), size: m.GetFileLength(), dl: m}, true
	case msg.GetPtvMessage() != nil:
		m := msg.GetPtvMessage()
		return mediaItem{kind: "video", mime: m.GetMimetype(), caption: m.GetCaption(), size: m.GetFileLength(), dl: m}, true
	case msg.GetAudioMessage() != nil:
		m := msg.GetAudioMessage()
		return mediaItem{kind: "audio", mime: m.GetMimetype(), size: m.GetFileLength(), dl: m}, true
	case msg.GetDocumentMessage() != nil:
		m := msg.GetDocumentMessage()
		return mediaItem{kind: "document", mime: m.GetMimetype(), fileName: m.GetFileName(), caption: m.GetCaption(), size: m.GetFileLength(), dl: m}, true
	case msg.GetStickerMessage() != nil:
		m := msg.GetStickerMessage()
		return mediaItem{kind: "sticker", mime: m.GetMimetype(), size: m.GetFileLength(), dl: m}, true
	}
	return mediaItem{}, false
}

// storeAttachment keeps the downloadable fields of a media message under an opaque ref and
// returns the attachment that names it.
func storeAttachment(ctx context.Context, db *sql.DB, m mediaItem) (network.Attachment, error) {
	ref, err := storeMedia(ctx, db, m.kind, m.dl)
	if err != nil {
		return network.Attachment{}, err
	}
	return network.Attachment{
		Slot:      0,
		MediaRef:  ref,
		MediaType: attachmentType(m.mime),
		Name:      attachmentName(m),
		ByteSize:  m.size,
	}, nil
}

// storeMedia writes one downloadable message to the account database and returns its ref. The
// ref is random, so it reveals nothing about the media.
func storeMedia(ctx context.Context, db *sql.DB, kind string, dl downloadable) (string, error) {
	body, err := proto.Marshal(dl)
	if err != nil {
		return "", err
	}
	if len(body) > maxMediaBodyBytes {
		return "", ErrTooLarge
	}
	ref, err := randomRef()
	if err != nil {
		return "", err
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO media_refs (media_ref, kind, body) VALUES (?, ?, ?)`, ref, kind, body); err != nil {
		return "", err
	}
	if err := pruneRows(ctx, db, "media_refs", maxMediaRefRows); err != nil {
		return "", err
	}
	return ref, nil
}

// loadMedia returns the stored kind and body for a ref.
func loadMedia(ctx context.Context, db *sql.DB, ref string) (string, []byte, error) {
	var kind string
	var body []byte
	err := db.QueryRowContext(ctx, `SELECT kind, body FROM media_refs WHERE media_ref = ?`, ref).Scan(&kind, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, ErrMediaNotFound
	}
	return kind, body, err
}

// newDownloadable decodes a stored body into the message type its kind names.
func newDownloadable(kind string, body []byte) (downloadable, error) {
	var dl downloadable
	switch kind {
	case "image":
		dl = &waE2E.ImageMessage{}
	case "video":
		dl = &waE2E.VideoMessage{}
	case "audio":
		dl = &waE2E.AudioMessage{}
	case "document":
		dl = &waE2E.DocumentMessage{}
	case "sticker":
		dl = &waE2E.StickerMessage{}
	default:
		return nil, ErrMediaNotFound
	}
	if err := proto.Unmarshal(body, dl); err != nil {
		return nil, err
	}
	return dl, nil
}

// attachmentType is the stored MIME type, or the generic type when the message gave none.
func attachmentType(mime string) string {
	mime = cleanText(mime, 127)
	if mime == "" {
		return defaultMediaType
	}
	return mime
}

// attachmentName is the document's own basename, or kind plus an extension from the MIME subtype.
func attachmentName(m mediaItem) string {
	if name := safeBaseName(m.fileName); name != "" {
		return name
	}
	ext := "bin"
	if _, sub, ok := strings.Cut(m.mime, "/"); ok {
		var b strings.Builder
		for _, r := range strings.ToLower(sub) {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				b.WriteRune(r)
			}
		}
		if b.Len() > 0 && b.Len() <= 10 {
			ext = b.String()
		}
	}
	return m.kind + "." + ext
}

// safeBaseName drops directory parts, NUL and control characters, and rejects "." and "..".
func safeBaseName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = cleanText(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name), maxFileNameChars)
	name = strings.TrimSpace(name)
	if name == "." || name == ".." {
		return ""
	}
	return name
}

const maxFileNameChars = 255

// limitedMediaClient is the HTTP client for WhatsApp media downloads with the body cap applied.
// whatsmeow reads a download body whole, so the cap is what keeps an understated FileLength from
// buffering more than the host allows.
func limitedMediaClient() *http.Client {
	return newMediaHTTPClient(&http.Client{Transport: http.DefaultTransport})
}

// newMediaHTTPClient wraps base so that no media response is read past maxMediaBytes. A body
// declared longer than the cap is refused before any byte is read; an undeclared one is cut off
// at the cap with ErrTooLarge.
func newMediaHTTPClient(base *http.Client) *http.Client {
	next := base.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	return &http.Client{
		Transport:     capTransport{next: next},
		CheckRedirect: base.CheckRedirect,
		Jar:           base.Jar,
		Timeout:       base.Timeout,
	}
}

// capTransport enforces the media body cap on every response.
type capTransport struct {
	next http.RoundTripper
}

func (c capTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := c.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.ContentLength > maxMediaBytes {
		_ = resp.Body.Close()
		return nil, ErrTooLarge
	}
	resp.Body = &capBody{rc: resp.Body, r: io.LimitReader(resp.Body, maxMediaBytes+1)}
	return resp, nil
}

// capBody reads at most maxMediaBytes+1 bytes and fails the read on the first byte past the cap.
type capBody struct {
	rc   io.ReadCloser
	r    io.Reader
	seen int64
}

func (b *capBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.seen += int64(n)
	if b.seen > maxMediaBytes {
		return 0, ErrTooLarge
	}
	return n, err
}

func (b *capBody) Close() error { return b.rc.Close() }

// FetchMedia streams one attachment. It refuses anything larger than the request's cap, or than the
// host's 32 MiB, before any byte is written, and writes in chunks of at most 512 KiB.
func (n *Network) FetchMedia(ctx context.Context, req network.MediaRequest, sink network.MediaSink) error {
	acct, ok := n.accountByID(req.AccountID)
	if !ok {
		return ErrUnknownAccount
	}
	limit := min(req.MaxBytes, maxMediaBytes)
	db, err := n.accountDB(ctx, acct)
	if err != nil {
		return err
	}
	kind, body, err := loadMedia(ctx, db, req.MediaRef)
	if err != nil {
		return err
	}
	dl, err := newDownloadable(kind, body)
	if err != nil {
		return err
	}
	if dl.GetFileLength() > limit {
		return ErrTooLarge
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	client := n.clientOf(acct)
	if client == nil {
		return ErrUnknownAccount
	}
	data, err := client.Download(ctx, dl)
	if err != nil {
		return err
	}
	if uint64(len(data)) > limit {
		return ErrTooLarge
	}
	for off := 0; off < len(data); off += mediaChunkSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := min(off+mediaChunkSize, len(data))
		if err := sink.WriteChunk(ctx, data[off:end]); err != nil {
			return err
		}
	}
	return nil
}
