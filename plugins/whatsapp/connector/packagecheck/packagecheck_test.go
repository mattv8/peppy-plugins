// SPDX-License-Identifier: GPL-3.0-or-later

// Package packagecheck verifies a built WhatsApp plugin package with Peppy's own package reader. It is skipped
// unless PEPPY_PLUGIN_PACKAGE names the ZIP.
package packagecheck

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mattv8/peppy/services/connector/bridge/plugin/pkg"
)

const (
	pluginID = "pro.peppy.whatsapp"
	network  = "whatsapp"
)

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

func TestPackage(t *testing.T) {
	path := os.Getenv("PEPPY_PLUGIN_PACKAGE")
	if path == "" {
		t.Skip("PEPPY_PLUGIN_PACKAGE is not set")
	}
	sigPath := os.Getenv("PEPPY_PLUGIN_SIGNATURE")
	keyPath := os.Getenv("PEPPY_PLUGIN_PUBLIC_KEY")
	if (sigPath == "") != (keyPath == "") {
		t.Fatal("set both PEPPY_PLUGIN_SIGNATURE and PEPPY_PLUGIN_PUBLIC_KEY, or neither")
	}
	sum := readChecksum(t, path+".sha256")
	p, err := pkg.Open(path, pkg.Pin{SHA256: sum})
	if err != nil {
		t.Fatalf("open %s with its SHA-256 pin: %v", path, err)
	}
	checkPackage(t, p)

	if sigPath != "" {
		key, err := pkg.ParsePublicKey(readFile(t, keyPath))
		if err != nil {
			t.Fatalf("parse public key: %v", err)
		}
		signed, err := pkg.Open(path, pkg.Pin{PublicKey: key, Signature: readFile(t, sigPath)})
		if err != nil {
			t.Fatalf("open %s with its signature: %v", path, err)
		}
		if signed.SHA256() != sum {
			t.Fatalf("signed package hash %s differs from %s", signed.SHA256(), sum)
		}
		checkPackage(t, signed)
	}
}

// checkPackage binds the package to the expected plugin and extracts every platform the manifest lists.
func checkPackage(t *testing.T, p *pkg.Package) {
	t.Helper()
	expect := pkg.Expect{ID: pluginID, Version: os.Getenv("PEPPY_PLUGIN_VERSION"), Network: network}
	if err := p.Bind(expect); err != nil {
		t.Fatalf("bind %+v: %v", expect, err)
	}
	m := p.Manifest()
	if len(m.Programs) == 0 {
		t.Fatal("manifest lists no programs")
	}
	for platform, want := range m.Programs {
		dir := filepath.Join(t.TempDir(), strings.ReplaceAll(platform, "/", "-"))
		// pkg.Extract seals the directories to 0500. Restore owner write access before t.TempDir's cleanup
		// runs, which is LIFO and so runs this first. The restore also covers a failed extraction.
		t.Cleanup(func() { makeWritable(dir) })
		got, err := p.Extract(dir, platform)
		if err != nil {
			t.Fatalf("extract %s: %v", platform, err)
		}
		if got.SHA256 != want.SHA256 {
			t.Fatalf("extract %s: program hash %s, want %s", platform, got.SHA256, want.SHA256)
		}
	}
}

// makeWritable gives the owner write access on every directory under dir, so the files inside can be removed as
// a non-root user. A missing dir is not an error.
func makeWritable(dir string) {
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			return os.Chmod(path, 0o700)
		}
		return nil
	})
}

func readChecksum(t *testing.T, path string) string {
	t.Helper()
	fields := strings.Fields(string(readFile(t, path)))
	if len(fields) == 0 || !sha256Hex.MatchString(fields[0]) {
		t.Fatalf("%s does not start with a SHA-256 hex digest", path)
	}
	return fields[0]
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}
