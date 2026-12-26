# folder-lift

A Go CLI utility that traverses a directory breadth-first and collapses matched parent folders by moving their contents up one level.

## Installation

```bash
go build -o folder-lift .

```

## Usage

```bash
folder-lift [--dedupe] <root-folder-path> <target-folder-names...>
```

- `<root-folder-path>` is scanned recursively; the root folder itself is never collapsed.
- `<target-folder-names...>` lists folder names to collapse by moving their contents up one level. At least one name is required.
- `--dedupe` also collapses folders whose name matches an ancestor folder within the scan root.
- `--ignore-case` (`-i`) matches target names, `--dedupe` ancestor names, and `--exclude` patterns case-insensitively.
- `--dry-run` (`-n`) prints planned moves without modifying the filesystem.
- `--max-depth N` limits scanning relative to the root (0 means unlimited).
- `--exclude PATTERN` skips entries whose name matches the glob pattern (repeatable). Direct entries matching an exclude stay inside a collapsed folder.
- `.git`, `.hg`, and `.svn` are excluded by default. Use `--no-default-excludes` to scan them.
- Empty target folders are removed after lifting. Use `--keep-empty` to preserve them.

A summary line is printed after each run:

```text
Lifted 2 folders, moved 5 entries, resolved 1 conflict.
```

### Exit Codes

- `0`: completed successfully
- `1`: runtime error
- `2`: invalid arguments or usage error

### Example

Given this initial structure:

```text
src/
└── app/
    └── match_me/
        ├── config.json
        └── assets/
            └── logo.png

```

Running the command:

```bash
folder-lift ./src match_me

```

Transforms the structure to:

```text
src/
└── app/
    ├── config.json
    └── assets/
        └── logo.png

```

## Name Conflicts

Lifted entries are merged with existing entries in the parent folder instead of skipping collisions:

- Identical files are deduplicated.
- Differing files are both kept; the existing destination file is renamed to a unique name.
- File-versus-folder conflicts are merged, keeping both entries.

## Output Format

The tool prints all file and folder movements as they occur:

```text
src/app/match_me/config.json
--> src/app/config.json

src/app/match_me/assets
--> src/app/assets

```

## Testing

Run the test suite using:

```bash
go test -v ./...
```
