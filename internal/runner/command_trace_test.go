package runner

import (
	"path/filepath"
	"testing"
)

func TestTaskfileRelativeDir(t *testing.T) {
	base := filepath.Join(string(filepath.Separator), "repo")
	for _, tc := range []struct {
		dir  string
		want string
	}{
		{base, "."},
		{filepath.Join(base, "sub"), "sub"},
		{filepath.Join(base, "sub", "worker"), "sub/worker"},
		{filepath.Join(string(filepath.Separator), "other"), ""},
		{filepath.Join(string(filepath.Separator), "repo2"), ""},
	} {
		if got := taskfileRelativeDir(base, tc.dir); got != tc.want {
			t.Errorf("taskfileRelativeDir(%q, %q) = %q, want %q", base, tc.dir, got, tc.want)
		}
	}
}

func TestResolveRecordedDir(t *testing.T) {
	base := filepath.Join(string(filepath.Separator), "repo")
	rec := recordedCommand{DirRel: "sub/worker"}
	if err := resolveRecordedDir(base, &rec); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(base, "sub", "worker"); rec.Dir != want {
		t.Fatalf("resolved dir = %q, want %q", rec.Dir, want)
	}

	recorded := filepath.Join(string(filepath.Separator), "oldrepo", "sub", "worker")
	rec = recordedCommand{Dir: recorded, DirRel: "sub/worker"}
	if err := resolveRecordedDir(base, &rec); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(base, "sub", "worker"); rec.Dir != want {
		t.Fatalf("moved checkout dir = %q, want %q", rec.Dir, want)
	}

	recorded = filepath.Join(base, "sub", "worker")
	rec = recordedCommand{Dir: recorded, DirRel: "sub/worker"}
	if err := resolveRecordedDir(base, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Dir != recorded {
		t.Fatalf("same checkout dir = %q, want recorded spelling %q", rec.Dir, recorded)
	}

	for _, rel := range []string{"../outside", filepath.Join(string(filepath.Separator), "tmp")} {
		rec := recordedCommand{DirRel: rel}
		if err := resolveRecordedDir(base, &rec); err == nil {
			t.Fatalf("resolveRecordedDir(%q) succeeded, want error", rel)
		}
	}
}
