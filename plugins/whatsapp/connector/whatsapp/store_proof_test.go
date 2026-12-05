// SPDX-License-Identifier: GPL-3.0-or-later

package whatsapp

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/mattv8/peppy/services/connector/bridge/store"
	"go.mau.fi/whatsmeow/proto/waAdv"
)

const plaintextMarker = "PLAINTEXT-MARKER-wa-a-7f3a"

// TestDeviceStoreIsEncryptedAndKeyed proves the whatsmeow device store lives only inside the host's
// SQLCipher account database: the file is not plain SQLite, holds no plaintext, and a wrong key
// fails to open it.
func TestDeviceStoreIsEncryptedAndKeyed(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	key := testKey(t)
	accounts, err := store.OpenAccounts(dir, store.NewKeyring(append([]byte(nil), key...)))
	if err != nil {
		t.Fatal(err)
	}
	db, err := accounts.OpenAccount(ctx, NetworkID, aliceJID)
	if err != nil {
		t.Fatalf("OpenAccount: %v", err)
	}
	client, err := newWhatsmeowClient(ctx, db)
	if err != nil {
		t.Fatalf("newWhatsmeowClient: %v", err)
	}
	wm := client.(*whatsmeowClient)
	// A paired device carries an account record; a stub one is enough for the store write.
	wm.cli.Store.ID = ptrJID(mustJID(aliceJID))
	wm.cli.Store.Account = &waAdv.ADVSignedDeviceIdentity{
		Details:             []byte(plaintextMarker),
		AccountSignature:    bytes.Repeat([]byte{1}, 64),
		AccountSignatureKey: bytes.Repeat([]byte{2}, 32),
		DeviceSignature:     bytes.Repeat([]byte{3}, 64),
	}
	wm.cli.Store.PushName = plaintextMarker
	if err := wm.cli.Store.Save(ctx); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if err := accounts.DeleteAccount(ctx, NetworkID, "no-such-account"); err != nil {
		t.Fatalf("unrelated delete: %v", err)
	}
	if err := accounts.(interface{ Close() error }).Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	files, problems, err := plaintextFindings(dir)
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("no store files written")
	}
	if len(problems) > 0 {
		t.Fatalf("store exposes plaintext: %v", problems)
	}

	wrong := make([]byte, len(key))
	copy(wrong, key)
	wrong[0] ^= 0xff
	other, err := store.OpenAccounts(dir, store.NewKeyring(wrong))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.OpenAccount(ctx, NetworkID, aliceJID); err == nil {
		t.Fatal("wrong key opened the device store")
	}
}

// TestPlaintextCheckDiscriminates is the negative control for the store proof: a plain SQLite file
// holding the same marker must fail the same check, so a pass above means something.
func TestPlaintextCheckDiscriminates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plain.db")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE secrets (v TEXT); INSERT INTO secrets VALUES (?)`, plaintextMarker); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	files, problems, err := plaintextFindings(dir)
	if err != nil {
		t.Fatal(err)
	}
	if files != 1 {
		t.Fatalf("files = %d, want 1", files)
	}
	if len(problems) == 0 {
		t.Fatal("a plain SQLite file passed the plaintext check")
	}
}

// plaintextFindings walks dir and reports every file readable as plain SQLite or containing the
// plaintext marker. It returns how many files it inspected.
func plaintextFindings(dir string) (int, []string, error) {
	var files int
	var problems []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		name := filepath.Base(path)
		if bytes.HasPrefix(data, []byte("SQLite format 3\x00")) {
			problems = append(problems, fmt.Sprintf("%s is readable as plain SQLite", name))
		}
		if bytes.Contains(data, []byte(plaintextMarker)) {
			problems = append(problems, fmt.Sprintf("%s contains plaintext device data", name))
		}
		return nil
	})
	return files, problems, err
}

func ptrJID[T any](v T) *T { return &v }
