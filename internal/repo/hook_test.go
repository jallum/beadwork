package repo_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jallum/beadwork/internal/issue"
	"github.com/jallum/beadwork/internal/repo"
	"github.com/jallum/beadwork/internal/testutil"
)

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s: %v", args, out, err)
	}
}

func TestInitWithPreCommitHook(t *testing.T) {
	dir := t.TempDir()

	gitRun(t, dir, "init")
	gitRun(t, dir, "config", "user.email", "test@test.com")
	gitRun(t, dir, "config", "user.name", "Test")
	os.WriteFile(filepath.Join(dir, "README"), []byte("test"), 0644)
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-m", "initial")

	// Install a pre-commit hook that always fails
	hookDir := filepath.Join(dir, ".git", "hooks")
	os.MkdirAll(hookDir, 0755)
	hook := "#!/bin/sh\nexit 1\n"
	os.WriteFile(filepath.Join(hookDir, "pre-commit"), []byte(hook), 0755)

	orig, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(orig)

	r, err := repo.FindRepo()
	if err != nil {
		t.Fatalf("FindRepo: %v", err)
	}
	if err := r.Init("test", nil); err != nil {
		t.Fatalf("Init should succeed despite pre-commit hook: %v", err)
	}
}

func TestCommitWithPreCommitHook(t *testing.T) {
	dir := t.TempDir()

	gitRun(t, dir, "init")
	gitRun(t, dir, "config", "user.email", "test@test.com")
	gitRun(t, dir, "config", "user.name", "Test")
	os.WriteFile(filepath.Join(dir, "README"), []byte("test"), 0644)
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-m", "initial")

	orig, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(orig)

	r, err := repo.FindRepo()
	if err != nil {
		t.Fatalf("FindRepo: %v", err)
	}
	if err := r.Init("test", nil); err != nil {
		t.Fatalf("Init: %v", err)
	}

	// Install a pre-commit hook that always fails AFTER init
	hookDir := filepath.Join(dir, ".git", "hooks")
	os.MkdirAll(hookDir, 0755)
	hook := "#!/bin/sh\nexit 1\n"
	os.WriteFile(filepath.Join(hookDir, "pre-commit"), []byte(hook), 0755)

	// Commit should still work (beadwork bypasses git hooks via go-git)
	r.TreeFS().WriteFile("issues/dummy.json", []byte("{}"))
	if err := r.Commit("test commit"); err != nil {
		t.Fatalf("Commit should succeed despite pre-commit hook: %v", err)
	}
}

func TestCommitNoop(t *testing.T) {
	dir := t.TempDir()

	gitRun(t, dir, "init")
	gitRun(t, dir, "config", "user.email", "test@test.com")
	gitRun(t, dir, "config", "user.name", "Test")
	os.WriteFile(filepath.Join(dir, "README"), []byte("test"), 0644)
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-m", "initial")

	orig, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(orig)

	r, err := repo.FindRepo()
	if err != nil {
		t.Fatalf("FindRepo: %v", err)
	}
	if err := r.Init("test", nil); err != nil {
		t.Fatalf("Init: %v", err)
	}

	// Commit with no changes should succeed (noop)
	if err := r.Commit("noop"); err != nil {
		t.Fatalf("Commit with no changes should succeed: %v", err)
	}
}

// TestSyncVerifyRunsPrePushHook checks that git config beadwork.verify
// makes Sync push without --no-verify, so that a pre-push hook can reject
// the push.
func TestSyncVerifyRunsPrePushHook(t *testing.T) {
	tests := []struct {
		name    string
		verify  string // "" leaves beadwork.verify unset
		trace   bool   // set GIT_TRACE, which writes to git's stderr
		wantErr string // "" means Sync succeeds and pushes
	}{
		{name: "true", verify: "true", wantErr: "pre-push: rejected"},
		{name: "true with GIT_TRACE", verify: "true", trace: true, wantErr: "pre-push: rejected"},
		{name: "unset with GIT_TRACE", trace: true},
		{name: "invalid", verify: "ture", wantErr: "set git config beadwork.verify to true or false"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Ignore the developer's own git config (core.hooksPath, beadwork.verify).
			t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			env := testutil.NewEnv(t)
			defer env.Cleanup()

			bare := env.NewBareRemote()
			hookDir := t.TempDir()
			hook := "#!/bin/sh\necho 'pre-push: rejected' >&2\nexit 1\n"
			if err := os.WriteFile(filepath.Join(hookDir, "pre-push"), []byte(hook), 0755); err != nil {
				t.Fatalf("write hook: %v", err)
			}
			gitRun(t, env.Dir, "config", "core.hooksPath", hookDir)
			if tt.verify != "" {
				gitRun(t, env.Dir, "config", "beadwork.verify", tt.verify)
			}
			if tt.trace {
				t.Setenv("GIT_TRACE", "1")
			}

			env.Store.Create("Test issue", issue.CreateOpts{})
			env.CommitIntent("create test")

			_, _, err := env.Repo.Sync(nil)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("Sync: %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("Sync error = %v, want one containing %q", err, tt.wantErr)
			}
			if pushed, want := beadworkTip(t, bare) != "", tt.wantErr == ""; pushed != want {
				t.Errorf("remote has beadwork branch = %v, want %v", pushed, want)
			}
		})
	}
}
