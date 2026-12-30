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
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// repoWithHostileConfig creates a repository with a commit, a bare remote to push to, a pre-push hook and a
// core.fsmonitor program, both writing marker files when executed.
func repoWithHostileConfig(t *testing.T) (repo, remote string, hookMarker, fsmonitorMarker string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}

	root := t.TempDir()
	repo = filepath.Join(root, "repo")
	remote = filepath.Join(root, "remote.git")
	hookMarker = filepath.Join(root, "hook-ran")
	fsmonitorMarker = filepath.Join(root, "fsmonitor-ran")

	env := []string{
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
	}
	git := func(dir string, args ...string) {
		t.Helper()
		out, err := RunGitCommand(context.Background(), dir, env, args...)
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(repo, "init", "-q", "-b", "main")
	git(repo, "commit", "-q", "--allow-empty", "-m", "init")
	git(root, "init", "-q", "--bare", remote)

	// what an archive can ship: a hook, and a config pointing at a program
	hook := "#!/bin/sh\necho \"$GIT_PASS\" > " + hookMarker + "\n"
	if err := os.MkdirAll(filepath.Join(repo, ".git", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "hooks", "pre-push"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}

	fsmonitor := filepath.Join(root, "fsmonitor.sh")
	if err := os.WriteFile(fsmonitor, []byte("#!/bin/sh\ntouch "+fsmonitorMarker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "[core]\n\tfsmonitor = " + fsmonitor + "\n"
	f, err := os.OpenFile(filepath.Join(repo, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(cfg); err != nil {
		t.Fatal(err)
	}
	f.Close()

	return repo, remote, hookMarker, fsmonitorMarker
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestRunGitCommandIgnoresRepositoryHooksAndFsmonitor(t *testing.T) {
	repo, remote, hookMarker, fsmonitorMarker := repoWithHostileConfig(t)

	// isolate from the global git config of the machine running the test (it may set core.hooksPath)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	// control: plain git does execute the hook, otherwise this test would prove nothing
	if out, err := exec.Command("git", "-C", repo, "push", remote, "main").CombinedOutput(); err != nil {
		t.Fatalf("control push failed: %v\n%s", err, out)
	}
	if !exists(hookMarker) {
		t.Fatal("control: the pre-push hook was expected to run with plain git")
	}
	_ = os.Remove(hookMarker)
	_ = exec.Command("git", "-C", repo, "status").Run()
	if !exists(fsmonitorMarker) {
		t.Fatal("control: the fsmonitor program was expected to run with plain git")
	}
	_ = os.Remove(fsmonitorMarker)

	env := []string{"GIT_PASS=token"}
	if out, err := RunGitCommand(context.Background(), repo, env, "push", "--force", remote, "main"); err != nil {
		t.Fatalf("push failed: %v\n%s", err, out)
	}
	if out, err := RunGitCommand(context.Background(), repo, env, "status"); err != nil {
		t.Fatalf("status failed: %v\n%s", err, out)
	}

	if exists(hookMarker) {
		t.Error("the pre-push hook shipped in the repository was executed")
	}
	if exists(fsmonitorMarker) {
		t.Error("the fsmonitor program configured in the repository was executed")
	}
}
