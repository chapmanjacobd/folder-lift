package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/alecthomas/kong"
	"github.com/chapmanjacobd/merge"
)

const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

var defaultExcludes = []string{".git", ".hg", ".svn"}

type CLI struct {
	Root              string   `arg:"" help:"Root directory to scan." type:"existingdir"`
	Targets           []string `arg:"" help:"Folder names to match and collapse."`
	Dedupe            bool     `help:"Remove any parent folders with the same name for each given path."`
	IgnoreCase        bool     `help:"Match target names, dedupe names, and exclude patterns case-insensitively." short:"i" aliases:"case-insensitive"`
	MaxDepth          int      `help:"Maximum directory depth to scan relative to root (0 = unlimited)." default:"0"`
	Exclude           []string `help:"Glob patterns for entry names to skip (repeatable)."`
	NoDefaultExcludes bool     `help:"Disable default excludes (.git, .hg, .svn)."`
	KeepEmpty         bool     `help:"Keep target folders that become empty after lifting."`
	DryRun            bool     `help:"Show planned moves without modifying the filesystem." short:"n"`
}

type MoveArgs struct {
	Root              string
	Targets           map[string]bool
	Dedupe            bool
	IgnoreCase        bool
	MaxDepth          int
	Exclude           []string
	NoDefaultExcludes bool
	KeepEmpty         bool
	DryRun            bool
	Out               io.Writer
}

type Stats struct {
	LiftedFolders int
	MovedEntries  int
	Conflicts     int
}

func (s Stats) Summary(dryRun bool) string {
	if dryRun {
		return fmt.Sprintf("Dry run: would lift %s, move %s, resolve %s.",
			plural(s.LiftedFolders, "folder", "folders"),
			plural(s.MovedEntries, "entry", "entries"),
			plural(s.Conflicts, "conflict", "conflicts"),
		)
	}
	return fmt.Sprintf("Lifted %s, moved %s, resolved %s.",
		plural(s.LiftedFolders, "folder", "folders"),
		plural(s.MovedEntries, "entry", "entries"),
		plural(s.Conflicts, "conflict", "conflicts"),
	)
}

func plural(n int, singular, pluralForm string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, singular)
	}
	return fmt.Sprintf("%d %s", n, pluralForm)
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(argv []string, stdout, stderr io.Writer) int {
	var cli CLI
	parser, err := kong.New(&cli, kong.Name("folder-lift"))
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return exitError
	}

	if _, err := parser.Parse(argv); err != nil {
		fmt.Fprintf(stderr, "%s\n", strings.TrimSpace(err.Error()))
		return exitUsage
	}

	targetMap := make(map[string]bool)
	for _, target := range cli.Targets {
		targetMap[target] = true
	}

	args := MoveArgs{
		Root:              filepath.Clean(cli.Root),
		Targets:           targetMap,
		Dedupe:            cli.Dedupe,
		IgnoreCase:        cli.IgnoreCase,
		MaxDepth:          cli.MaxDepth,
		Exclude:           cli.Exclude,
		NoDefaultExcludes: cli.NoDefaultExcludes,
		KeepEmpty:         cli.KeepEmpty,
		DryRun:            cli.DryRun,
		Out:               stdout,
	}

	stats, err := collapseLayersStats(args)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return exitError
	}

	fmt.Fprintln(stdout, stats.Summary(args.DryRun))
	return exitOK
}

type dirTask struct {
	logical  string
	physical string
	depth    int
}

func collapseLayers(args MoveArgs) error {
	_, err := collapseLayersStats(args)
	return err
}

func collapseLayersStats(args MoveArgs) (Stats, error) {
	if args.MaxDepth < 0 {
		return Stats{}, fmt.Errorf("max depth must be >= 0, got %d", args.MaxDepth)
	}

	excludes := effectiveExcludes(args)
	for _, pattern := range excludes {
		if _, err := filepath.Match(pattern, ""); err != nil {
			return Stats{}, fmt.Errorf("invalid exclude pattern %q: %w", pattern, err)
		}
	}

	out := args.Out
	if out == nil {
		out = os.Stdout
	}

	absRoot, err := filepath.Abs(args.Root)
	if err != nil {
		return Stats{}, err
	}

	var stats Stats
	queue := []dirTask{{logical: args.Root, physical: args.Root, depth: 0}}
	queued := map[string]bool{args.Root: true}

	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		delete(queued, current.logical)

		if info, err := os.Stat(current.physical); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return stats, err
		} else if !info.IsDir() {
			continue
		}

		// If the current directory itself matches a target (and isn't the root), collapse it
		isTarget := matchesTarget(filepath.Base(current.logical), args.Targets, args.IgnoreCase)
		if args.Dedupe && !isTarget {
			absDir, err := filepath.Abs(current.logical)
			if err != nil {
				return stats, err
			}
			isTarget = hasDuplicateNameInPath(absDir, absRoot, args.IgnoreCase)
		}

		if current.logical != args.Root && isTarget {
			lifted, err := liftDirectoryContents(current, args, excludes, absRoot, out, &stats)
			if err != nil {
				return stats, err
			}
			// Re-evaluate lifted directories at their new locations.
			front := make([]dirTask, 0, len(lifted))
			for _, task := range lifted {
				if !queued[task.logical] {
					queued[task.logical] = true
					front = append(front, task)
				}
			}
			queue = append(front, queue...)
			continue
		}

		entries, err := os.ReadDir(current.physical)
		if err != nil {
			return stats, err
		}

		for _, entry := range entries {
			if !entry.IsDir() || isExcluded(entry.Name(), excludes, args.IgnoreCase) {
				continue
			}
			next := dirTask{
				logical:  filepath.Join(current.logical, entry.Name()),
				physical: filepath.Join(current.physical, entry.Name()),
				depth:    current.depth + 1,
			}
			if args.MaxDepth > 0 && next.depth > args.MaxDepth {
				continue
			}
			if !queued[next.logical] {
				queued[next.logical] = true
				queue = append(queue, next)
			}
		}
	}
	return stats, nil
}

func liftDirectoryContents(current dirTask, args MoveArgs, excludes []string, absRoot string, out io.Writer, stats *Stats) ([]dirTask, error) {
	return collapseDirectory(
		current.logical,
		current.physical,
		filepath.Dir(current.logical),
		filepath.Dir(current.physical),
		current.depth,
		!args.KeepEmpty,
		args,
		excludes,
		absRoot,
		out,
		stats,
	)
}

// collapseDirectory moves the contents of srcPhysical up into the given
// destination parent. When dedupe is enabled, an entry whose destination would
// duplicate an ancestor is collapsed directly into that destination parent
// instead of first creating a duplicate folder and collapsing it afterwards.
// Directory entries that themselves match a target are also collapsed directly
// so nested same-name targets are not moved into their own parent directory.
func collapseDirectory(srcLogical, srcPhysical, destParentLogical, destParentPhysical string, depth int, removeSelf bool, args MoveArgs, excludes []string, absRoot string, out io.Writer, stats *Stats) ([]dirTask, error) {
	entries, err := os.ReadDir(srcPhysical)
	if err != nil {
		return nil, err
	}
	if !args.DryRun {
		entries = symlinksFirst(entries)
	}

	stats.LiftedFolders++

	var lifted []dirTask
	for _, entry := range entries {
		name := entry.Name()
		if isExcluded(name, excludes, args.IgnoreCase) {
			continue
		}

		srcEntryLogical := filepath.Join(srcLogical, name)
		srcEntryPhysical := filepath.Join(srcPhysical, name)
		destLogical := filepath.Join(destParentLogical, name)
		destPhysical := filepath.Join(destParentPhysical, name)

		if entry.IsDir() && (matchesTarget(name, args.Targets, args.IgnoreCase) ||
			(args.Dedupe && duplicatesAncestor(destLogical, absRoot, args.IgnoreCase))) {
			hasExcluded, err := hasExcludedDirectEntry(srcEntryPhysical, excludes, args.IgnoreCase)
			if err != nil {
				return nil, err
			}
			// KeepEmpty preserves resolved destination folders rather than
			// eliding them. A same-name child resolves to the current target
			// folder itself, which the caller preserves.
			sameLogicalPath := destLogical == srcLogical
			if args.IgnoreCase {
				sameLogicalPath = strings.EqualFold(destLogical, srcLogical)
			}
			preserveDestination := args.KeepEmpty && !removeSelf && !sameLogicalPath
			if !hasExcluded && !preserveDestination {
				nested, err := collapseDirectory(srcEntryLogical, srcEntryPhysical, destParentLogical, destParentPhysical, depth, true, args, excludes, absRoot, out, stats)
				if err != nil {
					return nil, err
				}
				lifted = append(lifted, nested...)
				continue
			}
		}

		fmt.Fprintf(out, "%s\n--> %s\n\n", srcEntryLogical, destLogical)

		if destPhysical != srcPhysical {
			if _, err := os.Lstat(destPhysical); err == nil {
				stats.Conflicts++
			} else if !os.IsNotExist(err) {
				return nil, err
			}
		}

		if !args.DryRun {
			cli := &merge.CLI{
				Sources:        []string{srcEntryPhysical},
				Destination:    destParentPhysical,
				FileOverFile:   "delete-src-hash rename-dest",
				FileOverFolder: "merge",
				FolderOverFile: "merge",
				Parent:         entry.IsDir(),
			}
			if err := merge.Run(cli); err != nil {
				return nil, err
			}

			if _, err := os.Lstat(srcEntryPhysical); err == nil {
				return nil, fmt.Errorf("failed to lift %s: entry still exists", srcEntryPhysical)
			} else if !os.IsNotExist(err) {
				return nil, err
			}
		}

		stats.MovedEntries++
		if entry.IsDir() {
			taskPhysical := destPhysical
			if args.DryRun {
				taskPhysical = srcEntryPhysical
			}
			lifted = append(lifted, dirTask{
				logical:  destLogical,
				physical: taskPhysical,
				depth:    depth,
			})
		}
	}

	if removeSelf && !args.DryRun {
		remaining, err := os.ReadDir(srcPhysical)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if len(remaining) == 0 {
			if err := os.Remove(srcPhysical); err != nil && !os.IsNotExist(err) {
				return nil, err
			}
		}
	}

	return lifted, nil
}

func hasExcludedDirectEntry(path string, excludes []string, ignoreCase bool) (bool, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if isExcluded(entry.Name(), excludes, ignoreCase) {
			return true, nil
		}
	}
	return false, nil
}

func duplicatesAncestor(p, root string, ignoreCase bool) bool {
	absPath, err := filepath.Abs(p)
	if err != nil {
		return false
	}
	return hasDuplicateNameInPath(absPath, root, ignoreCase)
}

// symlinksFirst moves symlink entries to the front so relative symlinks are
// moved while their targets still exist in the source directory.
func symlinksFirst(entries []os.DirEntry) []os.DirEntry {
	ordered := make([]os.DirEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			ordered = append(ordered, entry)
		}
	}
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink == 0 {
			ordered = append(ordered, entry)
		}
	}
	return ordered
}

func effectiveExcludes(args MoveArgs) []string {
	capacity := len(args.Exclude)
	if !args.NoDefaultExcludes {
		capacity += len(defaultExcludes)
	}
	excludes := make([]string, 0, capacity)
	if !args.NoDefaultExcludes {
		excludes = append(excludes, defaultExcludes...)
	}
	excludes = append(excludes, args.Exclude...)
	return excludes
}

func matchesTarget(name string, targets map[string]bool, ignoreCase bool) bool {
	if targets[name] {
		return true
	}
	if !ignoreCase {
		return false
	}
	for target := range targets {
		if strings.EqualFold(name, target) {
			return true
		}
	}
	return false
}

func isExcluded(name string, patterns []string, ignoreCase bool) bool {
	for _, pattern := range patterns {
		matchName := name
		matchPattern := pattern
		if ignoreCase {
			matchName = strings.ToLower(name)
			matchPattern = strings.ToLower(pattern)
		}
		if matched, err := filepath.Match(matchPattern, matchName); err == nil && matched {
			return true
		}
	}
	return false
}

func hasDuplicateNameInPath(p, root string, ignoreCase bool) bool {
	base := filepath.Base(p)
	if base == string(filepath.Separator) || base == "." || base == ".." {
		return false
	}
	dir := filepath.Dir(p)
	for {
		dirBase := filepath.Base(dir)
		if dirBase == base || (ignoreCase && strings.EqualFold(dirBase, base)) {
			return true
		}
		if dir == root {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return false
}
