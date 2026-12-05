// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/mattv8/peppy/services/connector/bridge/network"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// chunkSink records each chunk it is given.
type chunkSink struct {
	mu     sync.Mutex
	chunks [][]byte
}

func (c *chunkSink) WriteChunk(_ context.Context, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.chunks = append(c.chunks, append([]byte(nil), data...))
	return nil
}

func (c *chunkSink) snapshot() [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([][]byte(nil), c.chunks...)
}

// startMediaNetwork starts a network whose client serves data from Download, then receives one
// image message so that the network holds a media ref for it. It returns the ref.
func startMediaNetwork(t *testing.T, data []byte, fileLength uint64) (*Network, *mediaClient, string) {
	t.Helper()
	sink := &recordingSink{}
	accounts := newTestAccounts(t)
	seedAccounts(t, accounts, map[string]string{aliceJID: "Alice"})
	client := &mediaClient{fakeClient: newFakeClient(aliceJID), data: data}
	n := New()
	n.factory = func(context.Context, *sql.DB) (waClient, error) { return client, nil }
	if err := n.Start(context.Background(), sink, accounts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Stop(context.Background()) })

	evt := incomingDM("MEDIA1", "")
	evt.Message = &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Mimetype:      proto.String("image/jpeg"),
		FileLength:    proto.Uint64(fileLength),
		DirectPath:    proto.String("/v/t62/abc"),
		MediaKey:      bytes.Repeat([]byte{1}, 32),
		FileSHA256:    bytes.Repeat([]byte{2}, 32),
		FileEncSHA256: bytes.Repeat([]byte{3}, 32),
	}}
	client.emit(evt)
	msg := decode[network.MessagePayload](t, sink.allEvents()[len(sink.allEvents())-1])
	if len(msg.Attachments) != 1 {
		t.Fatalf("attachments = %+v", msg.Attachments)
	}
	return n, client, msg.Attachments[0].MediaRef
}

func mediaRequest(t *testing.T, ref string, maxBytes uint64) network.MediaRequest {
	t.Helper()
	req, err := network.NewMediaRequest(uuid.NewString(), NetworkID, aliceJID, ref, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestFetchMediaStreamsBoundedChunks(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), 80*1024) // 1.25 MiB
	n, client, ref := startMediaNetwork(t, data, uint64(len(data)))
	sink := &chunkSink{}

	if err := n.FetchMedia(context.Background(), mediaRequest(t, ref, 4<<20), sink); err != nil {
		t.Fatalf("FetchMedia: %v", err)
	}
	chunks := sink.snapshot()
	var joined []byte
	for _, c := range chunks {
		if len(c) == 0 || len(c) > 512*1024 {
			t.Fatalf("chunk of %d bytes outside 1..512 KiB", len(c))
		}
		joined = append(joined, c...)
	}
	if !bytes.Equal(joined, data) {
		t.Fatalf("streamed %d bytes, want %d identical", len(joined), len(data))
	}
	if len(chunks) < 3 {
		t.Fatalf("chunks = %d, want at least 3 for 1.25 MiB", len(chunks))
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.downloads != 1 {
		t.Fatalf("downloads = %d, want 1", client.downloads)
	}
	if _, ok := client.downloaded.(*waE2E.ImageMessage); !ok {
		t.Fatalf("downloaded %T, want *waE2E.ImageMessage", client.downloaded)
	}
}

func TestFetchMediaRefusesDeclaredOversizeBeforeDownload(t *testing.T) {
	n, client, ref := startMediaNetwork(t, []byte("unused"), 5<<20)
	sink := &chunkSink{}

	err := n.FetchMedia(context.Background(), mediaRequest(t, ref, 1<<20), sink)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.downloads != 0 || len(sink.snapshot()) != 0 {
		t.Fatalf("downloads = %d, chunks = %d; both must be zero", client.downloads, len(sink.snapshot()))
	}
}

func TestFetchMediaRefusesActualOversizeBeforeWriting(t *testing.T) {
	data := bytes.Repeat([]byte{7}, 2<<20)
	n, _, ref := startMediaNetwork(t, data, 10) // declared size lies
	sink := &chunkSink{}

	err := n.FetchMedia(context.Background(), mediaRequest(t, ref, 1<<20), sink)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if len(sink.snapshot()) != 0 {
		t.Fatal("oversized media was partly written")
	}
}

func TestFetchMediaUnknownRefIsNotFound(t *testing.T) {
	n, _, _ := startMediaNetwork(t, []byte("x"), 1)
	err := n.FetchMedia(context.Background(), mediaRequest(t, "does-not-exist", 1<<20), &chunkSink{})
	if !errors.Is(err, ErrMediaNotFound) {
		t.Fatalf("err = %v, want ErrMediaNotFound", err)
	}
}

func TestFetchMediaHonoursCancelledContext(t *testing.T) {
	data := bytes.Repeat([]byte{9}, 1<<20)
	n, _, ref := startMediaNetwork(t, data, uint64(len(data)))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sink := &chunkSink{}

	if err := n.FetchMedia(ctx, mediaRequest(t, ref, 4<<20), sink); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(sink.snapshot()) != 0 {
		t.Fatal("cancelled fetch wrote chunks")
	}
}

func TestFetchMediaForUnknownAccountFails(t *testing.T) {
	n, _, ref := startMediaNetwork(t, []byte("x"), 1)
	req, err := network.NewMediaRequest(uuid.NewString(), NetworkID, "15559999999@s.whatsapp.net", ref, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.FetchMedia(context.Background(), req, &chunkSink{}); !errors.Is(err, ErrUnknownAccount) {
		t.Fatalf("err = %v, want ErrUnknownAccount", err)
	}
}

// zeroReader yields n zero bytes without allocating them.
type zeroReader struct{ n int64 }

func (z *zeroReader) Read(p []byte) (int, error) {
	if z.n <= 0 {
		return 0, io.EOF
	}
	k := int64(len(p))
	if k > z.n {
		k = z.n
	}
	clear(p[:k])
	z.n -= k
	return int(k), nil
}

// countingBody reports how many bytes the transport's body had to yield.
type countingBody struct {
	io.Reader
	read *int64
}

func (c countingBody) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	*c.read += int64(n)
	return n, err
}

func (countingBody) Close() error { return nil }

// fakeMediaTransport answers every request with a body of size bytes and the declared length.
type fakeMediaTransport struct {
	size     int64
	declared int64
	read     int64
}

func (f *fakeMediaTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode:    http.StatusOK,
		Status:        "200 OK",
		Header:        http.Header{},
		Body:          countingBody{Reader: &zeroReader{n: f.size}, read: &f.read},
		ContentLength: f.declared,
		Request:       req,
	}, nil
}

func TestMediaTransportRefusesBodyOverCapAsTooLarge(t *testing.T) {
	ft := &fakeMediaTransport{size: maxMediaBytes + 1, declared: -1}
	client := newMediaHTTPClient(&http.Client{Transport: ft})

	resp, err := client.Get("https://media.example/blob")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer resp.Body.Close()
	_, err = io.ReadAll(resp.Body)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ReadAll err = %v, want ErrTooLarge", err)
	}
	if ft.read > maxMediaBytes+1 {
		t.Fatalf("transport yielded %d bytes, want at most cap+1", ft.read)
	}
}

func TestMediaTransportAllowsBodyAtCap(t *testing.T) {
	ft := &fakeMediaTransport{size: maxMediaBytes, declared: maxMediaBytes}
	client := newMediaHTTPClient(&http.Client{Transport: ft})

	resp, err := client.Get("https://media.example/blob")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || int64(len(data)) != maxMediaBytes {
		t.Fatalf("read %d bytes, err %v; want %d and nil", len(data), err, maxMediaBytes)
	}
}

func TestMediaTransportRefusesDeclaredOverCapWithoutReading(t *testing.T) {
	ft := &fakeMediaTransport{size: 1 << 20, declared: maxMediaBytes + 1}
	client := newMediaHTTPClient(&http.Client{Transport: ft})

	_, err := client.Get("https://media.example/blob")
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Get err = %v, want ErrTooLarge", err)
	}
	if ft.read != 0 {
		t.Fatalf("read %d bytes of a body declared over the cap", ft.read)
	}
}
