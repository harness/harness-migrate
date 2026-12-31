// Copyright 2023 Harness, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package util

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

type zipEntry struct {
	name string
	body string
	mode os.FileMode
}

func writeTestZip(t *testing.T, path string, entries []zipEntry) {
	t.Helper()

	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(e.mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestUnzip(t *testing.T) {
	root := t.TempDir()
	archive := filepath.Join(root, "ok.zip")
	dest := filepath.Join(root, "dest")

	writeTestZip(t, archive, []zipEntry{
		{name: "org/", mode: os.ModeDir | 0o700},
		{name: "org/repo/info.json", body: "{}", mode: 0o755}, // exec bit must be dropped
	})

	if err := Unzip(archive, dest); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dest, "org", "repo", "info.json"))
	if err != nil || string(got) != "{}" {
		t.Fatalf("unexpected content %q, err %v", got, err)
	}

	fi, err := os.Stat(filepath.Join(dest, "org", "repo", "info.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != extractedFileMode {
		t.Errorf("file mode = %v, want %v", fi.Mode().Perm(), extractedFileMode)
	}
}

func TestUnzipRejectsPathTraversal(t *testing.T) {
	names := []string{
		"../escape.txt",
		"legit/../../escape.txt",
		"../../app/git",
		"/tmp/escape-abs.txt",
		"..",
	}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			archive := filepath.Join(root, "evil.zip")
			dest := filepath.Join(root, "sub", "dest")
			if err := os.MkdirAll(dest, 0o755); err != nil {
				t.Fatal(err)
			}

			writeTestZip(t, archive, []zipEntry{
				{name: "legit/README.md", body: "ok", mode: 0o644},
				{name: name, body: "pwned", mode: 0o755},
			})

			if err := Unzip(archive, dest); err == nil {
				t.Fatalf("expected error for entry %q", name)
			}

			// nothing may be written outside of dest
			for _, p := range []string{
				filepath.Join(root, "escape.txt"),
				filepath.Join(root, "sub", "escape.txt"),
				filepath.Join(root, "app", "git"),
				"/tmp/escape-abs.txt",
			} {
				if _, err := os.Stat(p); err == nil {
					t.Errorf("file %s was written outside of the destination", p)
				}
			}
		})
	}
}

func TestUnzipSkipsSymlinkEntries(t *testing.T) {
	root := t.TempDir()
	archive := filepath.Join(root, "link.zip")
	dest := filepath.Join(root, "dest")

	writeTestZip(t, archive, []zipEntry{
		{name: "link", body: "/etc", mode: os.ModeSymlink | 0o777},
		{name: "regular.txt", body: "ok", mode: 0o644},
	})

	if err := Unzip(archive, dest); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Lstat(filepath.Join(dest, "link")); !os.IsNotExist(err) {
		t.Errorf("symlink entry must not be extracted, Lstat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "regular.txt")); err != nil {
		t.Errorf("regular entry must still be extracted: %v", err)
	}
}

func TestUnzipRejectsWritingThroughExistingSymlink(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "outside")
	dest := filepath.Join(root, "dest")
	for _, d := range []string{outside, dest} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dest, "x")); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outside, "victim"), []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "victim"), filepath.Join(dest, "y")); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"x/cron.d/job", "x/new.txt", "y"} {
		archive := filepath.Join(root, "t.zip")
		writeTestZip(t, archive, []zipEntry{{name: name, body: "pwned", mode: 0o644}})

		if err := Unzip(archive, dest); err == nil {
			t.Errorf("expected error for entry %q", name)
		}
	}

	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Errorf("files were created outside of dest: %v", entries)
	}
	if got, _ := os.ReadFile(filepath.Join(outside, "victim")); string(got) != "original" {
		t.Errorf("file outside of dest was overwritten: %q", got)
	}
}
