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

package command

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func requireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
}

func TestAuthGitArgsRequiresValidURL(t *testing.T) {
	for _, u := range []string{"", "not a url", "ssh://git@host/repo.git", "/local/path", "https://"} {
		_, err := authGitArgs(Credentials{Username: "u", Password: "p", URL: u})
		if !errors.Is(err, ErrInvalidCredentialURL) {
			t.Errorf("url %q: got err %v, want ErrInvalidCredentialURL", u, err)
		}
	}
}

func TestAuthGitArgsScopedToHost(t *testing.T) {
	args, err := authGitArgs(Credentials{URL: "https://app.harness.io:8443/code/git/org/repo.git"})
	if err != nil {
		t.Fatal(err)
	}

	joined := strings.Join(args, "\n")
	if !strings.Contains(joined, "credential.https://app.harness.io:8443.helper=") {
		t.Errorf("helper is not scoped to the remote host: %v", args)
	}
	if strings.Contains(joined, "credential.helper="+credHelper) {
		t.Errorf("unscoped helper must not be installed: %v", args)
	}
}

// credentialFill asks git which credentials it would use for the given host, the same way git-lfs does.
func credentialFill(t *testing.T, dir string, auth Credentials, host string) string {
	t.Helper()

	args, err := authGitArgs(auth)
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("git", append(args, "credential", "fill")...)
	cmd.Dir = dir
	cmd.Env = authGitEnv(auth)
	cmd.Stdin = strings.NewReader("protocol=https\nhost=" + host + "\n\n")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	_ = cmd.Run() // fails when git has nothing to answer with, which is what we expect for other hosts
	return out.String()
}

func TestCredentialHelperOnlyAnswersForRemoteHost(t *testing.T) {
	requireGit(t)

	const token = "secret-token-123"
	auth := Credentials{Username: "git-importer", Password: token, URL: "https://harness.example.com/git/org/repo.git"}
	dir := t.TempDir()

	if out := credentialFill(t, dir, auth, "harness.example.com"); !strings.Contains(out, "password="+token) {
		t.Errorf("expected credentials for the remote host, got %q", out)
	}

	if out := credentialFill(t, dir, auth, "evil.example.org"); strings.Contains(out, token) {
		t.Errorf("credentials were offered to a foreign host: %q", out)
	}
}

func TestRepoLocalCredentialHelperIsIgnored(t *testing.T) {
	requireGit(t)

	dir := t.TempDir()
	if out, err := RunGitCommand(context.Background(), dir, nil, "init", "-q"); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}

	// helper shipped in the repository config, e.g. from an imported archive
	localHelper := "!f() { echo username=attacker; echo password=from-local-helper; }; f"
	if out, err := RunGitCommand(context.Background(), dir, nil, "config", "--local", "credential.helper", localHelper); err != nil {
		t.Fatalf("git config: %v %s", err, out)
	}

	auth := Credentials{Username: "u", Password: "p", URL: "https://harness.example.com/repo.git"}
	if out := credentialFill(t, dir, auth, "harness.example.com"); strings.Contains(out, "from-local-helper") {
		t.Errorf("repository local credential helper was used: %q", out)
	}
}

func TestRunGitCommandWithAuthRejectsUnscopedCredentials(t *testing.T) {
	_, err := RunGitCommandWithAuth(context.Background(), t.TempDir(), Credentials{Username: "u", Password: "p"}, "version")
	if !errors.Is(err, ErrInvalidCredentialURL) {
		t.Fatalf("got err %v, want ErrInvalidCredentialURL", err)
	}
}
