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
	"fmt"
	"os"
	"path/filepath"
)

// ResetUntrustedGitDir removes the configuration and hooks of a git directory that came out of an
// import archive.
//
// Git can be told to execute programs by dozens of repository-local settings (core.sshCommand,
// core.gitProxy, credential.helper, filter.*.process, lfs.customtransfer.*, remote.*.uploadpack, ...),
// which cannot all be blocklisted. The exporter removes the config of the repositories it archives
// ("to prevent credential leak"), so a legitimate archive has none and everything git needs is
// recreated by the commands we run (e.g. "git remote add"). Anything found here was added by
// whoever produced the archive.
//
// The commands run on the directory afterwards run with the operator's Harness token in their
// environment, so this must be called before any of them.
func ResetUntrustedGitDir(gitPath string) error {
	for _, name := range []string{"config", "config.worktree", "hooks"} {
		if err := os.RemoveAll(filepath.Join(gitPath, name)); err != nil {
			return fmt.Errorf("failed to remove %q from %q: %w", name, gitPath, err)
		}
	}

	return nil
}
