// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

package privacy

import "testing"

func TestProjectName(t *testing.T) {
	aliases := map[string]string{"/home/u/secret": "client-a"}
	cases := []struct{ id, path, mode, want string }{
		{"3f2a9c1e00000000", "/home/u/web", ModeHash, "project-3f2a9c1e"},
		{"3f2a9c1e00000000", "/home/u/web", ModeBasename, "web"},
		{"3f2a9c1e00000000", "/home/u/web", ModeFull, "/home/u/web"},
		{"3f2a9c1e00000000", "/home/u/secret", ModeFull, "client-a"},
		{"3f2a9c1e00000000", "", ModeBasename, "project-3f2a9c1e"},
		{"unknown", "", ModeFull, UnknownProject},
		{"abc", "/", ModeBasename, "project-abc"},
	}
	for _, c := range cases {
		if got := ProjectName(c.id, c.path, c.mode, aliases); got != c.want {
			t.Errorf("%+v = %q", c, got)
		}
	}
	if !LooksLikeAbsPath("x /home/u y", "") || LooksLikeAbsPath("project-1", "/home/u") || !LooksLikeAbsPath("/opt/me/x", "/opt/me") {
		t.Error("LooksLikeAbsPath")
	}
}

func FuzzProjectName(f *testing.F) {
	f.Add("3f2a9c1e00000000", "/home/u/web", "hash")
	f.Fuzz(func(t *testing.T, id, path, mode string) {
		got := ProjectName(id, path, mode, nil)
		if mode == ModeHash && path != "" && got == path && path != UnknownProject && id != "" && id != "unknown" && len(path) > 1 {
			if got != "project-"+id[:min(8, len(id))] {
				t.Fatalf("hash mode exposed the path: %q", got)
			}
		}
	})
}
