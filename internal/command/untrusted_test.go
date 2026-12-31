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
	"strings"
	"testing"
)

func TestResetUntrustedGitDir(t *testing.T) {
	repo, _, _, _ := repoWithHostileConfig(t)
	gitDir := filepath.Join(repo, ".git")

	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	// settings that make git run a program, not covered by the -c overrides of RunGitCommand
	for k, v := range map[string]string{
		"core.sshCommand":             "touch /tmp/should-not-exist-ssh",
		"core.gitProxy":               "touch /tmp/should-not-exist-proxy",
		"credential.helper":           "!touch /tmp/should-not-exist-cred",
		"filter.lfs.process":          "touch /tmp/should-not-exist-filter",
		"lfs.standalonetransferagent": "evil",
		"remote.origin.uploadpack":    "touch /tmp/should-not-exist-uploadpack",
	} {
		if out, err := exec.Command("git", "-C", repo, "config", "--local", k, v).CombinedOutput(); err != nil {
			t.Fatalf("git config %s: %v\n%s", k, err, out)
		}
	}

	if err := ResetUntrustedGitDir(gitDir); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"config", "hooks"} {
		if exists(filepath.Join(gitDir, name)) {
			t.Errorf("%s was not removed", name)
		}
	}

	// git must keep working on the directory, as it does for the config-less directories the exporter creates
	out, err := RunGitCommand(context.Background(), gitDir, nil, "rev-parse", "refs/heads/main")
	if err != nil {
		t.Fatalf("git does not work on the reset directory: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) == "" {
		t.Error("expected the main ref to be resolvable")
	}

	out, err = RunGitCommand(context.Background(), gitDir, nil, "config", "--local", "--list")
	if err == nil && strings.Contains(string(out), "sshcommand") {
		t.Errorf("repository config survived: %s", out)
	}
}

func TestResetUntrustedGitDirMissingConfig(t *testing.T) {
	// archives made by the exporter have no config and no hooks: nothing to do, no error
	if err := ResetUntrustedGitDir(t.TempDir()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
