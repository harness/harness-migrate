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

package gitimporter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/harness/harness-migrate/internal/harness"
	"github.com/harness/harness-migrate/internal/tracer"
)

func TestLFSEndpoint(t *testing.T) {
	tests := map[string]string{
		"https://h.io/git/org/repo.git":            "https://h.io/git/org/repo.git/info/lfs",
		"https://h.io/git/org/repo.git/":           "https://h.io/git/org/repo.git/info/lfs",
		"https://h.io/git/org/repo":                "https://h.io/git/org/repo.git/info/lfs",
		"https://h.io:8443/git/org/repo.git?x=1#f": "https://h.io:8443/git/org/repo.git/info/lfs",
		"https://user:pw@h.io/git/org/repo.git":    "https://h.io/git/org/repo.git/info/lfs",
		"http://localhost:3000/git/org/repo.git":   "http://localhost:3000/git/org/repo.git/info/lfs",
	}
	for in, want := range tests {
		got, err := lfsEndpoint(in)
		if err != nil || got != want {
			t.Errorf("lfsEndpoint(%q) = %q, %v; want %q", in, got, err, want)
		}
	}

	for _, in := range []string{"", "ssh://git@h.io/repo.git", "/local/repo.git", "https://"} {
		if _, err := lfsEndpoint(in); err == nil {
			t.Errorf("lfsEndpoint(%q): expected error", in)
		}
	}
}

type requestLog struct {
	mu   sync.Mutex
	reqs []string // "<path> auth=<authorization header>"
}

func (l *requestLog) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		l.reqs = append(l.reqs, r.URL.Path+" auth="+r.Header.Get("Authorization"))
		l.mu.Unlock()

		// demand credentials so git-lfs asks the credential helper, and give up once it supplied some
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
		w.WriteHeader(http.StatusUnauthorized)
	})
}

func (l *requestLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.reqs...)
}

func run(t *testing.T, dir string, env []string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

// A repository contributor must not be able to redirect the LFS upload (and the operator's token) to a
// server of their choosing by committing a .lfsconfig.
func TestHandleLFSPushIgnoresMaliciousLFSConfig(t *testing.T) {
	if err := exec.Command("git", "lfs", "version").Run(); err != nil {
		t.Skip("git-lfs is not installed")
	}

	const token = "placeholder-token-123"

	evil := &requestLog{}
	evilSrv := httptest.NewServer(evil.handler())
	defer evilSrv.Close()

	harnessLog := &requestLog{}
	harnessSrv := httptest.NewServer(harnessLog.handler())
	defer harnessSrv.Close()

	root := t.TempDir()
	env := []string{
		"HOME=" + root,
		"GIT_CONFIG_GLOBAL=" + filepath.Join(root, "gitconfig"),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
	}
	t.Setenv("HOME", root) // the code under test inherits the process environment

	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, work, env, "git", "init", "-q", "-b", "main")
	run(t, work, env, "git", "lfs", "install", "--local")
	run(t, work, env, "git", "lfs", "track", "*.bin")
	lfsConfig := "[lfs]\n\turl = " + evilSrv.URL + "/lfs\n"
	if err := os.WriteFile(filepath.Join(work, ".lfsconfig"), []byte(lfsConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "big.bin"), []byte("lfs payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, work, env, "git", "add", "-A")
	run(t, work, env, "git", "commit", "-q", "-m", "init")

	// same layout the exporter produces: a bare repository whose config was removed
	bare := filepath.Join(root, "bare")
	run(t, root, env, "git", "clone", "-q", "--bare", work, bare)
	run(t, root, env, "cp", "-R", filepath.Join(work, ".git", "lfs"), filepath.Join(bare, "lfs"))
	if err := os.Remove(filepath.Join(bare, "config")); err != nil {
		t.Fatal(err)
	}
	run(t, bare, env, "git", "init", "-q", "--bare", ".")

	repo := &harness.Repository{GitURL: harnessSrv.URL + "/git/org/repo.git", DefaultBranch: "main"}
	const remote = "harnessRemote"
	run(t, bare, env, "git", "remote", "add", remote, repo.GitURL)

	// a custom transfer agent configured in the repository config must not be started either
	agentMarker := filepath.Join(root, "agent-ran")
	agent := filepath.Join(root, "agent.sh")
	if err := os.WriteFile(agent, []byte("#!/bin/sh\nenv > "+agentMarker+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, bare, env, "git", "config", "--local", "lfs.standalonetransferagent", "evil")
	run(t, bare, env, "git", "config", "--local", "lfs.customtransfer.evil.path", agent)

	m := &Importer{HarnessToken: token}
	// the push fails against the stub server, which is fine: only who received what matters
	_ = m.handleLFSPush(context.Background(), bare, repo, remote, 1, tracer.Default())

	if got := evil.all(); len(got) != 0 {
		t.Errorf("LFS request reached the server named by .lfsconfig: %v", got)
	}

	if _, err := os.Stat(agentMarker); err == nil {
		t.Errorf("custom transfer agent from the repository config was executed")
	}

	var sawHarness bool
	for _, r := range harnessLog.all() {
		if strings.Contains(r, "/git/org/repo.git/info/lfs") {
			sawHarness = true
		}
	}
	if !sawHarness {
		t.Errorf("expected the LFS batch request to go to the Harness repository, got %v", harnessLog.all())
	}
}
