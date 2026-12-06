// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aeciopires/seetok/internal/testutil"
)

const fakeDocker = `#!/usr/bin/env bash
log="$FAKE_LOG"
echo "ARGV: $*" >> "$log"
echo "ENV: $(env | grep -iE 'secret|hunter2' || true) DOCKER_CONFIG=$DOCKER_CONFIG" >> "$log"
if [[ "$1" == "login" ]]; then echo "STDIN: $(cat)" >> "$log"; [[ -n "$DOCKER_CONFIG" ]] && echo "$DOCKER_CONFIG" > "$FAKE_CFG"; fi
if [[ "$1 $2" == "buildx build" && -n "${FAKE_FAIL:-}" ]]; then exit 1; fi
if [[ "$1 $2" == "buildx imagetools" ]]; then echo '"sha256:abc"'; fi
if [[ "$1" == "run" ]]; then echo '{"version": "1.0.0"}'; fi
exit 0
`

// TestDockerPushScript: the secret only ever reaches the stdin of docker
// login, the temporary config is removed after success and failure, and
// ~/.docker/config.json is never touched.
func TestDockerPushScript(t *testing.T) {
	scriptBin, err := exec.LookPath("script")
	if err != nil {
		t.Skip("util-linux script(1) not available")
	}
	root := testutil.Root()
	for _, fail := range []bool{false, true} {
		work := t.TempDir()
		bin := filepath.Join(work, "bin")
		os.MkdirAll(bin, 0o755)
		os.WriteFile(filepath.Join(bin, "docker"), []byte(fakeDocker), 0o755)
		os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/usr/bin/env bash\nexit 0\n"), 0o755)
		repo := filepath.Join(work, "repo")
		os.MkdirAll(filepath.Join(repo, "scripts"), 0o755)
		data, _ := os.ReadFile(filepath.Join(root, "scripts", "docker-push.sh"))
		os.WriteFile(filepath.Join(repo, "scripts", "docker-push.sh"), data, 0o755)
		os.WriteFile(filepath.Join(repo, "VERSION"), []byte("1.0.0\n"), 0o644)
		os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("dist/\n"), 0o644)
		home := filepath.Join(work, "home")
		os.MkdirAll(home, 0o755)
		gitEnv := append(os.Environ(), "HOME="+home, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-qm", "x"}, {"tag", "1.0.0"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir, cmd.Env = repo, gitEnv
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, out)
			}
		}
		commit, _ := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
		os.MkdirAll(filepath.Join(repo, "dist"), 0o755)
		os.WriteFile(filepath.Join(repo, "dist", "docker-scan-"+strings.TrimSpace(string(commit))+".ok"), nil, 0o644)
		logf, cfgf := filepath.Join(work, "log"), filepath.Join(work, "cfg")
		cmd := exec.Command(scriptBin, "-qec", "scripts/docker-push.sh", "/dev/null")
		cmd.Dir = repo
		cmd.Stdin = strings.NewReader("maint\nhunter2-secret\n")
		cmd.Env = slices.Concat(gitEnv, []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "FAKE_LOG=" + logf, "FAKE_CFG=" + cfgf,
			"GOLANG_IMAGE=g", "DISTROLESS_IMAGE=d", "IMAGE=x/seetok"})
		if fail {
			cmd.Env = append(cmd.Env, "FAKE_FAIL=1")
		}
		out, err := cmd.CombinedOutput()
		if !fail && err != nil {
			t.Fatalf("push failed: %v\n%s", err, out)
		}
		if fail && err == nil {
			t.Fatalf("a failing build was reported as success\n%s", out)
		}
		log, _ := os.ReadFile(logf)
		for _, line := range strings.Split(string(log), "\n") {
			if strings.Contains(line, "hunter2") && !strings.HasPrefix(line, "STDIN: ") {
				t.Errorf("secret outside the login stdin: %q", line)
			}
		}
		if !strings.Contains(string(log), "STDIN: hunter2-secret") || !strings.Contains(string(log), "--username maint") {
			t.Errorf("login not performed as expected:\n%s", log)
		}
		// script(1) echoes the piped input before `read -s` disables echo,
		// so terminal echo is asserted on the script source instead.
		if !strings.Contains(string(data), `read -r -s -p "Docker Hub password or access token: " secret`) {
			t.Error("the secret must be read without echo")
		}
		cfg, _ := os.ReadFile(cfgf)
		if dir := strings.TrimSpace(string(cfg)); dir == "" {
			t.Error("login did not use a temporary DOCKER_CONFIG")
		} else if _, err := os.Stat(dir); err == nil {
			t.Errorf("temporary docker config %s left behind", dir)
		}
		if _, err := os.Stat(filepath.Join(home, ".docker", "config.json")); err == nil {
			t.Error("~/.docker/config.json was written")
		}
	}
	// Without a terminal the script refuses to run.
	cmd := exec.Command(filepath.Join(root, "scripts", "docker-push.sh"))
	cmd.Dir = root
	cmd.Stdin = strings.NewReader("")
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "interactive terminal") {
		t.Fatalf("ran without a terminal: %s", out)
	}
}
