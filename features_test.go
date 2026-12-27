package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("failed to create parent dir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("failed to write %s: %v", path, err)
	}
}

func TestCollapseLayers_MaxDepth(t *testing.T) {
	tests := []struct {
		name        string
		maxDepth    int
		wantShallow bool
		wantDeep    bool
		wantErr     bool
	}{
		{name: "unlimited collapses both depths", maxDepth: 0, wantShallow: true, wantDeep: true},
		{name: "depth one collapses only direct child targets", maxDepth: 1, wantShallow: true, wantDeep: false},
		{name: "depth two collapses both", maxDepth: 2, wantShallow: true, wantDeep: true},
		{name: "negative depth is an error", maxDepth: -1, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			root := filepath.Join(tmpDir, "root")
			writeTestFile(t, filepath.Join(root, "drop", "shallow.txt"), "shallow")
			writeTestFile(t, filepath.Join(root, "one", "drop", "deep.txt"), "deep")

			err := collapseLayers(MoveArgs{
				Root:     root,
				Targets:  map[string]bool{"drop": true},
				MaxDepth: tt.maxDepth,
			})
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error for negative max depth")
				}
				return
			}
			if err != nil {
				t.Fatalf("collapseLayers failed: %v", err)
			}

			_, shallowErr := os.Stat(filepath.Join(root, "shallow.txt"))
			if tt.wantShallow && shallowErr != nil {
				t.Errorf("expected root/shallow.txt to exist")
			}
			if !tt.wantShallow && shallowErr == nil {
				t.Errorf("expected root/shallow.txt to be absent")
			}

			deepAtRoot := filepath.Join(root, "one", "deep.txt")
			_, deepErr := os.Stat(deepAtRoot)
			if tt.wantDeep && deepErr != nil {
				t.Errorf("expected root/one/deep.txt to exist")
			}
			if !tt.wantDeep {
				if deepErr == nil {
					t.Errorf("expected root/one/deep.txt to be absent")
				}
				if _, err := os.Stat(filepath.Join(root, "one", "drop", "deep.txt")); err != nil {
					t.Errorf("expected deep target to remain untouched: %v", err)
				}
			}
		})
	}
}

func TestCollapseLayers_DefaultExcludes(t *testing.T) {
	tests := []struct {
		name string
		dir  string
	}{
		{name: "git", dir: ".git"},
		{name: "hg", dir: ".hg"},
		{name: "svn", dir: ".svn"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			root := filepath.Join(tmpDir, "root")
			vcsTarget := filepath.Join(root, tt.dir, "drop")
			writeTestFile(t, filepath.Join(vcsTarget, "kept.txt"), "kept")
			writeTestFile(t, filepath.Join(root, "app", "drop", "lifted.txt"), "lifted")

			if err := collapseLayers(MoveArgs{
				Root:    root,
				Targets: map[string]bool{"drop": true},
			}); err != nil {
				t.Fatalf("collapseLayers failed: %v", err)
			}

			if _, err := os.Stat(filepath.Join(vcsTarget, "kept.txt")); err != nil {
				t.Errorf("expected %s contents to remain untouched: %v", vcsTarget, err)
			}
			if _, err := os.Stat(filepath.Join(root, "app", "lifted.txt")); err != nil {
				t.Errorf("expected app target to be collapsed: %v", err)
			}
		})
	}
}

func TestCollapseLayers_ExcludeKeepsExcludedEntriesInsideTarget(t *testing.T) {
	tmpDir := t.TempDir()
	root := filepath.Join(tmpDir, "root")
	writeTestFile(t, filepath.Join(root, "drop", ".git", "config"), "gitconfig")
	writeTestFile(t, filepath.Join(root, "drop", "file.txt"), "data")

	if err := collapseLayers(MoveArgs{
		Root:    root,
		Targets: map[string]bool{"drop": true},
	}); err != nil {
		t.Fatalf("collapseLayers failed: %v", err)
	}

	if got, err := os.ReadFile(filepath.Join(root, "file.txt")); err != nil || string(got) != "data" {
		t.Errorf("expected root/file.txt to be lifted, got %q (%v)", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "drop", ".git", "config")); err != nil || string(got) != "gitconfig" {
		t.Errorf("expected .git entry to stay inside drop, got %q (%v)", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		t.Errorf("expected .git not to be lifted out of drop")
	}
}

func TestCollapseLayers_CustomExcludeAndNoDefaultExcludes(t *testing.T) {
	t.Run("custom exclude pattern skips matching directories", func(t *testing.T) {
		tmpDir := t.TempDir()
		root := filepath.Join(tmpDir, "root")
		writeTestFile(t, filepath.Join(root, "vendor", "drop", "kept.txt"), "kept")
		writeTestFile(t, filepath.Join(root, "src", "drop", "lifted.txt"), "lifted")

		if err := collapseLayers(MoveArgs{
			Root:    root,
			Targets: map[string]bool{"drop": true},
			Exclude: []string{"vendor"},
		}); err != nil {
			t.Fatalf("collapseLayers failed: %v", err)
		}

		if _, err := os.Stat(filepath.Join(root, "vendor", "drop", "kept.txt")); err != nil {
			t.Errorf("expected vendor/drop to be untouched: %v", err)
		}
		if _, err := os.Stat(filepath.Join(root, "src", "lifted.txt")); err != nil {
			t.Errorf("expected src/drop to be collapsed: %v", err)
		}
	})

	t.Run("no default excludes allows scanning git", func(t *testing.T) {
		tmpDir := t.TempDir()
		root := filepath.Join(tmpDir, "root")
		writeTestFile(t, filepath.Join(root, ".git", "drop", "file.txt"), "data")

		if err := collapseLayers(MoveArgs{
			Root:              root,
			Targets:           map[string]bool{"drop": true},
			NoDefaultExcludes: true,
		}); err != nil {
			t.Fatalf("collapseLayers failed: %v", err)
		}

		if _, err := os.Stat(filepath.Join(root, ".git", "file.txt")); err != nil {
			t.Errorf("expected .git/drop to be collapsed when default excludes are disabled: %v", err)
		}
	})
}

func TestCollapseLayers_KeepEmpty(t *testing.T) {
	tests := []struct {
		name      string
		keepEmpty bool
		wantDir   bool
	}{
		{name: "default removes emptied target", keepEmpty: false, wantDir: false},
		{name: "keep-empty preserves emptied target", keepEmpty: true, wantDir: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			root := filepath.Join(tmpDir, "root")
			target := filepath.Join(root, "drop")
			writeTestFile(t, filepath.Join(target, "file.txt"), "data")

			if err := collapseLayers(MoveArgs{
				Root:      root,
				Targets:   map[string]bool{"drop": true},
				KeepEmpty: tt.keepEmpty,
			}); err != nil {
				t.Fatalf("collapseLayers failed: %v", err)
			}

			if _, err := os.Stat(filepath.Join(root, "file.txt")); err != nil {
				t.Errorf("expected file to be lifted: %v", err)
			}
			info, err := os.Stat(target)
			if tt.wantDir {
				if err != nil || !info.IsDir() {
					t.Errorf("expected empty target directory to be kept, got err=%v", err)
				}
			} else if !os.IsNotExist(err) {
				t.Errorf("expected target directory to be removed")
			}
		})
	}
}

func TestCollapseLayers_DryRun(t *testing.T) {
	tmpDir := t.TempDir()
	root := filepath.Join(tmpDir, "root")
	writeTestFile(t, filepath.Join(root, "a.txt"), "existing")
	writeTestFile(t, filepath.Join(root, "drop", "a.txt"), "lifted")
	writeTestFile(t, filepath.Join(root, "drop", "sub", "b.txt"), "nested")
	writeTestFile(t, filepath.Join(root, "drop", "drop", "deep.txt"), "deep")

	var out bytes.Buffer
	stats, err := collapseLayersStats(MoveArgs{
		Root:    root,
		Targets: map[string]bool{"drop": true},
		DryRun:  true,
		Out:     &out,
	})
	if err != nil {
		t.Fatalf("collapseLayersStats failed: %v", err)
	}

	if stats.LiftedFolders != 2 {
		t.Errorf("lifted folders = %d, want 2", stats.LiftedFolders)
	}
	if stats.MovedEntries != 3 {
		t.Errorf("moved entries = %d, want 3", stats.MovedEntries)
	}
	if stats.Conflicts != 1 {
		t.Errorf("conflicts = %d, want 1", stats.Conflicts)
	}

	for _, want := range []string{
		filepath.Join(root, "drop", "a.txt") + "\n--> " + filepath.Join(root, "a.txt"),
		filepath.Join(root, "drop", "sub") + "\n--> " + filepath.Join(root, "sub"),
		filepath.Join(root, "drop", "drop", "deep.txt") + "\n--> " + filepath.Join(root, "deep.txt"),
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q:\n%s", want, out.String())
		}
	}

	if got, err := os.ReadFile(filepath.Join(root, "drop", "a.txt")); err != nil || string(got) != "lifted" {
		t.Errorf("dry run modified source: %q (%v)", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "a.txt")); err != nil || string(got) != "existing" {
		t.Errorf("dry run modified destination: %q (%v)", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "sub")); err == nil {
		t.Errorf("dry run created destination directory")
	}
}

func TestCollapseLayersStats_CountsMovesAndConflicts(t *testing.T) {
	tmpDir := t.TempDir()
	root := filepath.Join(tmpDir, "root")
	writeTestFile(t, filepath.Join(root, "a.txt"), "existing")
	writeTestFile(t, filepath.Join(root, "drop", "a.txt"), "lifted")
	writeTestFile(t, filepath.Join(root, "drop", "b.txt"), "fresh")

	var out bytes.Buffer
	stats, err := collapseLayersStats(MoveArgs{
		Root:    root,
		Targets: map[string]bool{"drop": true},
		Out:     &out,
	})
	if err != nil {
		t.Fatalf("collapseLayersStats failed: %v", err)
	}

	if stats.LiftedFolders != 1 {
		t.Errorf("lifted folders = %d, want 1", stats.LiftedFolders)
	}
	if stats.MovedEntries != 2 {
		t.Errorf("moved entries = %d, want 2", stats.MovedEntries)
	}
	if stats.Conflicts != 1 {
		t.Errorf("conflicts = %d, want 1", stats.Conflicts)
	}
}

func TestRun_SummaryAndExitCodes(t *testing.T) {
	t.Run("success prints summary and returns zero", func(t *testing.T) {
		tmpDir := t.TempDir()
		root := filepath.Join(tmpDir, "root")
		writeTestFile(t, filepath.Join(root, "a.txt"), "existing")
		writeTestFile(t, filepath.Join(root, "drop", "a.txt"), "lifted")
		writeTestFile(t, filepath.Join(root, "drop", "b.txt"), "fresh")

		var out, errBuf bytes.Buffer
		code := run([]string{root, "drop"}, &out, &errBuf)
		if code != exitOK {
			t.Fatalf("exit code = %d, want %d (stderr: %s)", code, exitOK, errBuf.String())
		}
		want := "Lifted 1 folder, moved 2 entries, resolved 1 conflict.\n"
		if !strings.HasSuffix(out.String(), want) {
			t.Errorf("output does not end with %q:\n%s", want, out.String())
		}
	})

	t.Run("dry run prints would-be summary and leaves files", func(t *testing.T) {
		tmpDir := t.TempDir()
		root := filepath.Join(tmpDir, "root")
		writeTestFile(t, filepath.Join(root, "drop", "file.txt"), "data")

		var out, errBuf bytes.Buffer
		code := run([]string{"--dry-run", root, "drop"}, &out, &errBuf)
		if code != exitOK {
			t.Fatalf("exit code = %d, want %d (stderr: %s)", code, exitOK, errBuf.String())
		}
		want := "Dry run: would lift 1 folder, move 1 entry, resolve 0 conflicts.\n"
		if !strings.HasSuffix(out.String(), want) {
			t.Errorf("output does not end with %q:\n%s", want, out.String())
		}
		if _, err := os.Stat(filepath.Join(root, "drop", "file.txt")); err != nil {
			t.Errorf("dry run removed source file: %v", err)
		}
	})

	t.Run("missing arguments is a usage error", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(nil, &out, &errBuf)
		if code != exitUsage {
			t.Errorf("exit code = %d, want %d", code, exitUsage)
		}
		if errBuf.Len() == 0 {
			t.Errorf("expected usage error message on stderr")
		}
	})

	t.Run("runtime error returns one", func(t *testing.T) {
		tmpDir := t.TempDir()
		root := filepath.Join(tmpDir, "root")
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		var out, errBuf bytes.Buffer
		code := run([]string{"--max-depth=-1", root, "drop"}, &out, &errBuf)
		if code != exitError {
			t.Errorf("exit code = %d, want %d", code, exitError)
		}
		if errBuf.Len() == 0 {
			t.Errorf("expected error message on stderr")
		}
	})
}

func TestRun_FlagsWired(t *testing.T) {
	tmpDir := t.TempDir()
	root := filepath.Join(tmpDir, "root")
	writeTestFile(t, filepath.Join(root, "one", "drop", "deep.txt"), "deep")
	writeTestFile(t, filepath.Join(root, "drop", "shallow.txt"), "shallow")
	writeTestFile(t, filepath.Join(root, "vendor", "drop", "kept.txt"), "kept")

	var out, errBuf bytes.Buffer
	code := run([]string{
		"--max-depth", "1",
		"--exclude", "vendor",
		"--keep-empty",
		root, "drop",
	}, &out, &errBuf)
	if code != exitOK {
		t.Fatalf("exit code = %d, want %d (stderr: %s)", code, exitOK, errBuf.String())
	}

	if _, err := os.Stat(filepath.Join(root, "shallow.txt")); err != nil {
		t.Errorf("expected shallow target to be lifted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "drop")); err != nil {
		t.Errorf("expected --keep-empty to keep emptied target: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "one", "drop", "deep.txt")); err != nil {
		t.Errorf("expected --max-depth 1 to leave deep target untouched: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "vendor", "drop", "kept.txt")); err != nil {
		t.Errorf("expected --exclude vendor to leave vendor untouched: %v", err)
	}
}

func TestCollapseLayers_DedupeResolvesLiftedDestinationRecursively(t *testing.T) {
	tests := []struct {
		name   string
		dryRun bool
	}{
		{name: "real run", dryRun: false},
		{name: "dry run", dryRun: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			root := filepath.Join(tmpDir, "mnt", "d1", "check")
			sourceFile := filepath.Join(root, "d1", "check", "file.txt")
			writeTestFile(t, sourceFile, "data")

			var out bytes.Buffer
			stats, err := collapseLayersStats(MoveArgs{
				Root:    root,
				Targets: map[string]bool{"check": true, "d1": true},
				Dedupe:  true,
				DryRun:  tt.dryRun,
				Out:     &out,
			})
			if err != nil {
				t.Fatalf("collapseLayersStats failed: %v", err)
			}

			if stats.LiftedFolders != 2 {
				t.Errorf("lifted folders = %d, want 2", stats.LiftedFolders)
			}
			if stats.MovedEntries != 1 {
				t.Errorf("moved entries = %d, want 1", stats.MovedEntries)
			}

			wantMove := sourceFile + "\n--> " + filepath.Join(root, "file.txt")
			if !strings.Contains(out.String(), wantMove) {
				t.Errorf("output missing direct lift %q:\n%s", wantMove, out.String())
			}
			if strings.Contains(out.String(), filepath.Join("check", "check")) {
				t.Errorf("output should not create check/check:\n%s", out.String())
			}

			expectedFile := filepath.Join(root, "file.txt")
			if tt.dryRun {
				if _, err := os.Stat(sourceFile); err != nil {
					t.Errorf("dry run modified source file: %v", err)
				}
				if _, err := os.Stat(expectedFile); !os.IsNotExist(err) {
					t.Errorf("dry run created destination file")
				}
				return
			}
			if _, err := os.Stat(expectedFile); err != nil {
				t.Errorf("expected file to be lifted to %s: %v", expectedFile, err)
			}
			for _, absent := range []string{
				filepath.Join(root, "check"),
				filepath.Join(root, "d1"),
			} {
				if _, err := os.Lstat(absent); !os.IsNotExist(err) {
					t.Errorf("expected %s to be absent", absent)
				}
			}
		})
	}
}

func TestCollapseLayers_DedupePreservesExcludedEntries(t *testing.T) {
	tmpDir := t.TempDir()
	root := filepath.Join(tmpDir, "root")
	writeTestFile(t, filepath.Join(root, "x", "a", "target", "x", ".git", "config"), "gitconfig")

	if err := collapseLayers(MoveArgs{
		Root:    root,
		Targets: map[string]bool{"target": true},
		Dedupe:  true,
	}); err != nil {
		t.Fatalf("collapseLayers failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(root, "x", "a", "x", ".git", "config")); err != nil {
		t.Errorf("expected excluded entry to remain inside the resolved duplicate folder: %v", err)
	}
	for _, absent := range []string{
		filepath.Join(root, "x", "a", "target"),
		filepath.Join(root, "x", "a", "target", "x"),
	} {
		if _, err := os.Lstat(absent); !os.IsNotExist(err) {
			t.Errorf("expected %s to be absent", absent)
		}
	}
}

func TestCollapseLayers_DedupeExistingDestinationConflictOrder(t *testing.T) {
	tmpDir := t.TempDir()
	root := filepath.Join(tmpDir, "root")
	writeTestFile(t, filepath.Join(root, "x", "a", "target", "x", "file.txt"), "new")
	writeTestFile(t, filepath.Join(root, "x", "a", "x", "file.txt"), "existing")

	var out bytes.Buffer
	stats, err := collapseLayersStats(MoveArgs{
		Root:    root,
		Targets: map[string]bool{"target": true},
		Dedupe:  true,
		Out:     &out,
	})
	if err != nil {
		t.Fatalf("collapseLayersStats failed: %v", err)
	}

	// The pre-existing duplicate destination keeps the unsuffixed name; the
	// newly lifted source entry receives the conflict suffix.
	wantFiles := map[string]string{
		filepath.Join(root, "x", "a", "file.txt"):   "existing",
		filepath.Join(root, "x", "a", "file_1.txt"): "new",
	}
	for path, want := range wantFiles {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("expected file %s to exist: %v", path, err)
		} else if string(got) != want {
			t.Errorf("file %s content = %q, want %q", path, string(got), want)
		}
	}
	if stats.Conflicts != 1 {
		t.Errorf("conflicts = %d, want 1", stats.Conflicts)
	}
	for _, path := range []string{
		filepath.Join(root, "x", "a", "target"),
		filepath.Join(root, "x", "a", "x"),
	} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("expected %s to be absent", path)
		}
	}
}

func TestCollapseLayers_DedupePreservesNestedExcludedEntries(t *testing.T) {
	tests := []struct {
		name       string
		setupFiles map[string]string
		wantFiles  map[string]string
		wantAbsent []string
	}{
		{
			name: "excluded entry below non-duplicate child",
			setupFiles: map[string]string{
				"x/a/target/x/sub/.git/config": "gitconfig",
				"x/a/target/x/file.txt":        "data",
			},
			wantFiles: map[string]string{
				"x/a/file.txt":        "data",
				"x/a/sub/.git/config": "gitconfig",
			},
			wantAbsent: []string{"x/a/target"},
		},
		{
			name: "excluded entry below nested duplicate",
			setupFiles: map[string]string{
				"x/a/target/x/a/x/.git/config": "gitconfig",
				"x/a/target/x/a/x/file.txt":    "data",
			},
			wantFiles: map[string]string{
				"x/a/file.txt":      "data",
				"x/a/x/.git/config": "gitconfig",
			},
			wantAbsent: []string{"x/a/target"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			root := filepath.Join(tmpDir, "root")
			for path, content := range tt.setupFiles {
				writeTestFile(t, filepath.Join(root, filepath.FromSlash(path)), content)
			}

			if err := collapseLayers(MoveArgs{
				Root:    root,
				Targets: map[string]bool{"target": true},
				Dedupe:  true,
			}); err != nil {
				t.Fatalf("collapseLayers failed: %v", err)
			}

			for path, want := range tt.wantFiles {
				full := filepath.Join(root, filepath.FromSlash(path))
				got, err := os.ReadFile(full)
				if err != nil {
					t.Errorf("expected file %s to exist: %v", full, err)
				} else if string(got) != want {
					t.Errorf("file %s content = %q, want %q", full, string(got), want)
				}
			}
			for _, path := range tt.wantAbsent {
				full := filepath.Join(root, filepath.FromSlash(path))
				if _, err := os.Lstat(full); !os.IsNotExist(err) {
					t.Errorf("expected %s to be absent", full)
				}
			}
		})
	}
}

func TestCollapseLayers_RepeatedSameNameTarget(t *testing.T) {
	tests := []struct {
		name            string
		keepEmpty       bool
		wantOuterTarget bool
	}{
		{name: "default removes collapsed targets", keepEmpty: false, wantOuterTarget: false},
		{name: "keep-empty preserves outermost target", keepEmpty: true, wantOuterTarget: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			root := filepath.Join(tmpDir, "root")
			writeTestFile(t, filepath.Join(root, "sub", "sub", "sub", "file.txt"), "data")

			if err := collapseLayers(MoveArgs{
				Root:      root,
				Targets:   map[string]bool{"sub": true},
				KeepEmpty: tt.keepEmpty,
			}); err != nil {
				t.Fatalf("collapseLayers failed: %v", err)
			}

			got, err := os.ReadFile(filepath.Join(root, "file.txt"))
			if err != nil {
				t.Errorf("expected file to be lifted to root: %v", err)
			} else if string(got) != "data" {
				t.Errorf("file content = %q, want %q", string(got), "data")
			}
			for _, absent := range []string{
				filepath.Join(root, "sub", "sub"),
				filepath.Join(root, "sub", "sub", "sub"),
			} {
				if _, err := os.Lstat(absent); !os.IsNotExist(err) {
					t.Errorf("expected %s to be absent", absent)
				}
			}
			info, err := os.Stat(filepath.Join(root, "sub"))
			if tt.wantOuterTarget {
				if err != nil || !info.IsDir() {
					t.Errorf("expected outer target directory to be kept, got err=%v", err)
				}
			} else if !os.IsNotExist(err) {
				t.Errorf("expected outer target directory to be absent")
			}
		})
	}
}

func TestCollapseLayers_RepeatedSameNameTarget_IgnoreCaseKeepEmpty(t *testing.T) {
	tmpDir := t.TempDir()
	root := filepath.Join(tmpDir, "root")
	writeTestFile(t, filepath.Join(root, "Drop", "drop", "file.txt"), "data")

	if err := collapseLayers(MoveArgs{
		Root:       root,
		Targets:    map[string]bool{"drop": true},
		IgnoreCase: true,
		KeepEmpty:  true,
	}); err != nil {
		t.Fatalf("collapseLayers failed: %v", err)
	}

	if got, err := os.ReadFile(filepath.Join(root, "file.txt")); err != nil || string(got) != "data" {
		t.Errorf("expected file to be lifted to root: %q (%v)", got, err)
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("failed to read root: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("root entries = %d, want 2: %v", len(entries), entries)
	}
	if entries[0].Name() != "Drop" || entries[1].Name() != "file.txt" {
		t.Errorf("root entries = [%s, %s], want [Drop, file.txt]", entries[0].Name(), entries[1].Name())
	}
}

func TestCollapseLayers_DedupeKeepEmptyPreservesResolvedFolder(t *testing.T) {
	tmpDir := t.TempDir()
	root := filepath.Join(tmpDir, "root")
	writeTestFile(t, filepath.Join(root, "x", "a", "target", "x", "file.txt"), "data")

	if err := collapseLayers(MoveArgs{
		Root:      root,
		Targets:   map[string]bool{"target": true},
		Dedupe:    true,
		KeepEmpty: true,
	}); err != nil {
		t.Fatalf("collapseLayers failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(root, "x", "a", "file.txt")); err != nil {
		t.Errorf("expected file to be lifted: %v", err)
	}
	for _, want := range []string{
		filepath.Join(root, "x", "a", "target"),
		filepath.Join(root, "x", "a", "x"),
	} {
		info, err := os.Stat(want)
		if err != nil {
			t.Errorf("expected empty folder %s to be kept: %v", want, err)
		} else if !info.IsDir() {
			t.Errorf("expected %s to be a directory", want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "x", "a", "target", "x")); !os.IsNotExist(err) {
		t.Errorf("expected source duplicate folder to be moved to its resolved destination")
	}
}

func TestCollapseLayers_IgnoreCase(t *testing.T) {
	t.Run("case-sensitive by default", func(t *testing.T) {
		tmpDir := t.TempDir()
		root := filepath.Join(tmpDir, "root")
		writeTestFile(t, filepath.Join(root, "Drop", "file.txt"), "data")

		if err := collapseLayers(MoveArgs{
			Root:    root,
			Targets: map[string]bool{"drop": true},
		}); err != nil {
			t.Fatalf("collapseLayers failed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(root, "Drop", "file.txt")); err != nil {
			t.Errorf("expected Drop to remain untouched by default: %v", err)
		}
	})

	t.Run("target names match regardless of case", func(t *testing.T) {
		tmpDir := t.TempDir()
		root := filepath.Join(tmpDir, "root")
		writeTestFile(t, filepath.Join(root, "Drop", "file.txt"), "data")

		if err := collapseLayers(MoveArgs{
			Root:       root,
			Targets:    map[string]bool{"drop": true},
			IgnoreCase: true,
		}); err != nil {
			t.Fatalf("collapseLayers failed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(root, "file.txt")); err != nil {
			t.Errorf("expected Drop to be collapsed case-insensitively: %v", err)
		}
	})

	t.Run("dedupe matches ancestor names regardless of case", func(t *testing.T) {
		tmpDir := t.TempDir()
		root := filepath.Join(tmpDir, "root")
		writeTestFile(t, filepath.Join(root, "App", "app", "file.txt"), "data")

		if err := collapseLayers(MoveArgs{
			Root:       root,
			Targets:    map[string]bool{"unused": true},
			Dedupe:     true,
			IgnoreCase: true,
		}); err != nil {
			t.Fatalf("collapseLayers failed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(root, "App", "file.txt")); err != nil {
			t.Errorf("expected App/app to be deduplicated case-insensitively: %v", err)
		}
	})

	t.Run("exclude patterns match regardless of case", func(t *testing.T) {
		tmpDir := t.TempDir()
		root := filepath.Join(tmpDir, "root")
		writeTestFile(t, filepath.Join(root, "Vendor", "drop", "kept.txt"), "kept")
		writeTestFile(t, filepath.Join(root, "src", "drop", "lifted.txt"), "lifted")

		if err := collapseLayers(MoveArgs{
			Root:       root,
			Targets:    map[string]bool{"drop": true},
			Exclude:    []string{"vendor"},
			IgnoreCase: true,
		}); err != nil {
			t.Fatalf("collapseLayers failed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(root, "Vendor", "drop", "kept.txt")); err != nil {
			t.Errorf("expected Vendor to be excluded case-insensitively: %v", err)
		}
		if _, err := os.Stat(filepath.Join(root, "src", "lifted.txt")); err != nil {
			t.Errorf("expected src/drop to be collapsed: %v", err)
		}
	})
}

func TestRun_IgnoreCaseFlag(t *testing.T) {
	tmpDir := t.TempDir()
	root := filepath.Join(tmpDir, "root")
	writeTestFile(t, filepath.Join(root, "Drop", "file.txt"), "data")

	var out, errBuf bytes.Buffer
	code := run([]string{"--ignore-case", root, "drop"}, &out, &errBuf)
	if code != exitOK {
		t.Fatalf("exit code = %d, want %d (stderr: %s)", code, exitOK, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(root, "file.txt")); err != nil {
		t.Errorf("expected --ignore-case to collapse Drop: %v", err)
	}
}
