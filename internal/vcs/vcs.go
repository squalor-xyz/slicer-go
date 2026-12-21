package vcs

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"

	serrors "github.com/squalor-xyz/slicer-go/internal/errors"
)

// discoveryEnv lists the environment variables that change how git finds
// the repository for a directory. Their values are part of the cache key.
var discoveryEnv = []string{
	"GIT_CEILING_DIRECTORIES",
	"GIT_DIR",
	"GIT_WORK_TREE",
	"GIT_COMMON_DIR",
}

// Probes whose answer cannot change while a command runs. Only positive
// answers are kept; MERGE_HEAD and HEAD change under a command and are never
// kept. A long-lived process calls ClearCache where it reloads state.
var (
	cacheMu       sync.Mutex
	cacheIsRepo   = make(map[string]bool)
	cacheWorktree = make(map[string]string)
)

// cacheKey returns the cache key for dir: its absolute, symlink-resolved
// path followed by the value of each discoveryEnv variable.
func cacheKey(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	parts := []string{abs}
	for _, name := range discoveryEnv {
		value, set := os.LookupEnv(name)
		if !set {
			parts = append(parts, "\x01")
			continue
		}
		parts = append(parts, value)
	}
	return strings.Join(parts, "\x00")
}

// commitPattern matches a full SHA-1 or SHA-256 object id.
const commitPattern = `[0-9a-f]{40}(?:[0-9a-f]{24})?`

var (
	commitRE = regexp.MustCompile(`^` + commitPattern + `$`)
	// blobAtRE matches the one permitted show argument, COMMIT:./PATH.
	blobAtRE = regexp.MustCompile(`^` + commitPattern + `:\./[^\x00]+$`)
)

// openVerbs take any further arguments: they only read.
var openVerbs = map[string]bool{
	"rev-parse": true,
	"status":    true,
	"log":       true,
}

// exactForms lists the verbs whose arguments must equal one of the given
// tuples exactly.
var exactForms = map[string][][]string{
	"worktree": {{"list", "--porcelain"}},
	"branch":   {{"--all", "--format=%(refname)"}},
	"config": {
		{"--get", "user.name"},
		{"--get", "merge.slicer-generated.driver"},
		{"--get", "merge.slicer-index.driver"},
		{"--get", "merge.slicer-relay-roles.driver"},
		{"--get", "merge.slicer-slice.driver"},
		{"--get", "merge.slicer-items.driver"},
	},
}

// permitted reports whether argv is one of the allowlisted read-only forms.
func permitted(args []string) bool {
	if len(args) == 0 {
		return false
	}
	verb, rest := args[0], args[1:]
	if openVerbs[verb] {
		return true
	}
	if forms, ok := exactForms[verb]; ok {
		for _, form := range forms {
			if slices.Equal(rest, form) {
				return true
			}
		}
		return false
	}
	switch verb {
	case "merge-file":
		// -p writes the merge result to stdout instead of the first file.
		return len(rest) >= 1 && rest[0] == "-p"
	case "show":
		return len(rest) == 1 && blobAtRE.MatchString(rest[0])
	case "merge-base":
		return len(rest) == 2 && commitRE.MatchString(rest[0]) && commitRE.MatchString(rest[1])
	}
	return false
}

// GitResult holds the output of a git command.
type GitResult struct {
	Stdout []byte
	Stderr []byte
	Code   int
}

// run executes git with args in root. Any argv off the closed allowlist is
// refused with a *SlicerError of code "state" before a process starts. git
// inherits the process environment. When git cannot be started (for example
// it is not on PATH) run returns that exec error, which is not a
// *SlicerError.
func run(root string, args ...string) (GitResult, error) {
	if !permitted(args) {
		return GitResult{}, &serrors.SlicerError{
			Code:    "state",
			Message: "git " + strings.Join(args, " ") + " is not permitted; slicer runs only allowlisted read-only git commands",
		}
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return GitResult{}, err
		}
		code = exitErr.ExitCode()
	}
	return GitResult{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), Code: code}, nil
}

// rawOutput runs an allowlisted git command and returns its stdout, or false
// when git is missing, refuses, or exits non-zero.
func rawOutput(root string, args ...string) (string, bool) {
	res, err := run(root, args...)
	if err != nil || res.Code != 0 {
		return "", false
	}
	return string(res.Stdout), true
}

// output is rawOutput with surrounding whitespace trimmed.
func output(root string, args ...string) (string, bool) {
	out, ok := rawOutput(root, args...)
	return strings.TrimSpace(out), ok
}

// refusal returns err when it is an allowlist refusal (or another deliberate
// *SlicerError) and nil otherwise, so a missing git reads as no answer.
func refusal(err error) error {
	var se *serrors.SlicerError
	if errors.As(err, &se) {
		return err
	}
	return nil
}

// lines splits git output into lines without their line endings.
func lines(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, p := range parts {
		parts[i] = strings.TrimSuffix(p, "\r")
	}
	return parts
}

// resolvePath returns path absolute with symlinks resolved, or absolute and
// cleaned when it cannot be resolved (for example it does not exist).
func resolvePath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return filepath.Clean(abs)
}

// joinResolved resolves rel against base as the filesystem does: base is
// resolved first, so a ".." in rel leaves base's real parent, not the parent
// of a symlink. git prints relative paths against its physical working
// directory.
func joinResolved(base, rel string) string {
	if filepath.IsAbs(rel) {
		return resolvePath(rel)
	}
	return resolvePath(filepath.Join(resolvePath(base), rel))
}

// IsRepo reports whether dir is inside a git work tree. Positive answers are
// cached, keyed by the resolved directory path and the values of git's
// discovery environment variables (GIT_CEILING_DIRECTORIES, GIT_DIR,
// GIT_WORK_TREE, GIT_COMMON_DIR); negative answers are not cached, so a
// directory that becomes a repository is seen at once.
func IsRepo(dir string) bool {
	k := cacheKey(dir)
	cacheMu.Lock()
	cached := cacheIsRepo[k]
	cacheMu.Unlock()
	if cached {
		return true
	}
	out, ok := output(dir, "rev-parse", "--is-inside-work-tree")
	if !ok || out != "true" {
		return false
	}
	cacheMu.Lock()
	cacheIsRepo[k] = true
	cacheMu.Unlock()
	return true
}

// ClearCache forgets every cached IsRepo and WorktreeRoot answer.
func ClearCache() {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	cacheIsRepo = make(map[string]bool)
	cacheWorktree = make(map[string]string)
}

// WorktreeRoot returns the resolved top-level directory of the git worktree
// that contains dir (which may sit below it), or false when dir is not in a
// worktree. A found root is cached under the same key as IsRepo.
func WorktreeRoot(dir string) (string, bool) {
	k := cacheKey(dir)
	cacheMu.Lock()
	cached, seen := cacheWorktree[k]
	cacheMu.Unlock()
	if seen {
		return cached, true
	}
	out, ok := output(dir, "rev-parse", "--show-toplevel")
	if !ok || out == "" {
		return "", false
	}
	found := resolvePath(out)
	cacheMu.Lock()
	cacheWorktree[k] = found
	cacheMu.Unlock()
	return found, true
}

// AtWorktreeRoot reports whether root is the top of its git worktree, not a
// directory inside one.
func AtWorktreeRoot(root string) bool {
	here, ok := WorktreeRoot(root)
	return ok && here == resolvePath(root)
}

// GitCommonDir returns the resolved git directory shared by every worktree
// of the repository that contains dir, or false when dir is not in one. Two
// worktrees of one repository report the same common directory.
func GitCommonDir(dir string) (string, bool) {
	out, ok := output(dir, "rev-parse", "--git-common-dir")
	if !ok || out == "" {
		return "", false
	}
	return joinResolved(dir, out), true
}

// LinkedWorktreeCommonDir returns the repository's shared git directory when
// root is itself the top of a linked worktree (its own git directory differs
// from the common one), and false otherwise, including for a directory below
// a worktree's top.
func LinkedWorktreeCommonDir(root string) (string, bool) {
	if !AtWorktreeRoot(root) {
		return "", false
	}
	out, ok := rawOutput(root, "rev-parse", "--git-dir", "--git-common-dir")
	got := lines(out)
	if !ok || len(got) != 2 {
		return "", false
	}
	gitDir, common := joinResolved(root, got[0]), joinResolved(root, got[1])
	if gitDir == common {
		return "", false
	}
	return common, true
}

// worktreeEntry is one block of `git worktree list --porcelain` output.
// Branch is the full ref name, empty for a detached or bare worktree.
type worktreeEntry struct {
	Path   string
	Branch string
}

// parseWorktreePorcelain parses `git worktree list --porcelain` output. Each
// "worktree PATH" line starts a block; a "branch REF" line names that
// block's branch.
func parseWorktreePorcelain(porcelain string) []worktreeEntry {
	var entries []worktreeEntry
	for _, line := range lines(porcelain) {
		switch {
		case strings.HasPrefix(line, "worktree "):
			// git prints forward slashes; Python's Path uses the OS separator.
			entries = append(entries, worktreeEntry{Path: filepath.FromSlash(strings.TrimPrefix(line, "worktree "))})
		case strings.HasPrefix(line, "branch ") && len(entries) > 0:
			entries[len(entries)-1].Branch = strings.TrimPrefix(line, "branch ")
		}
	}
	return entries
}

// worktreeEntries lists root's repository's worktrees as git reports them,
// or nil when the listing fails. git reports physical (symlink-resolved)
// paths, so they compare directly with WorktreeRoot.
func worktreeEntries(root string) []worktreeEntry {
	out, ok := rawOutput(root, "worktree", "list", "--porcelain")
	if !ok {
		return nil
	}
	return parseWorktreePorcelain(out)
}

// SiblingWorktrees returns the other checkouts of root's repository, as git
// reports their paths, leaving out the one that contains root. They are
// sorted by path components, as Python sorts paths. It returns nil when root
// is not in a worktree.
func SiblingWorktrees(root string) []string {
	here, ok := WorktreeRoot(root)
	if !ok {
		return nil
	}
	var paths []string
	for _, e := range worktreeEntries(root) {
		if e.Path != here {
			paths = append(paths, e.Path)
		}
	}
	slices.SortFunc(paths, func(a, b string) int {
		return slices.Compare(strings.Split(filepath.ToSlash(a), "/"), strings.Split(filepath.ToSlash(b), "/"))
	})
	return paths
}

// WorktreeOnBranch returns the path of another checkout that has local
// branch checked out, or "" when none does. The checkout that contains root
// is never returned: it cannot be removed from inside itself. branch may be
// given with or without "refs/heads/".
func WorktreeOnBranch(root, branch string) string {
	here, _ := WorktreeRoot(root) // "" when root is in no worktree
	wanted := "refs/heads/" + strings.TrimPrefix(branch, "refs/heads/")
	for _, e := range worktreeEntries(root) {
		if e.Branch == wanted && e.Path != here {
			return e.Path
		}
	}
	return ""
}

// MergeInProgress reports whether the checkout that contains root has a
// merge to finish (MERGE_HEAD exists), including in a linked worktree.
func MergeInProgress(root string) bool {
	if !IsRepo(root) {
		return false
	}
	_, ok := output(root, "rev-parse", "-q", "--verify", "MERGE_HEAD")
	return ok
}

// RequireNoMerge refuses slicer state changes while git is merging root's
// checkout, with code "merge_in_progress".
func RequireNoMerge(root string) error {
	if !MergeInProgress(root) {
		return nil
	}
	return &serrors.SlicerError{
		Code: "merge_in_progress",
		Message: "Git merge in progress in " + root + "; finish or abort it before changing slicer state. " +
			"`slicer render` and `slicer sync` remain available for merge repair.",
	}
}

// Subjects returns up to limit recent commit subjects across all refs, as
// "SHORTHASH SUBJECT" lines newest first, leaving out merge commits. It
// returns nil when root is not a repository or git fails. Python's default
// limit is 2000.
func Subjects(root string, limit int) []string {
	if !IsRepo(root) {
		return nil
	}
	out, ok := rawOutput(root, "log", "--all", "--no-merges", fmt.Sprintf("--max-count=%d", limit), "--pretty=%h %s")
	if !ok {
		return nil
	}
	return lines(out)
}

// UntrackedUnder returns the files below rel (relative to root, which may sit
// below the repository top) that git does not track and does not ignore, as
// sorted slash-separated paths relative to root. It returns nil when root is
// not a repository or git fails.
func UntrackedUnder(root, rel string) []string {
	out, ok := output(root, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--", rel)
	if !ok {
		return nil
	}
	// porcelain paths are relative to the repository top, not to root.
	prefix, ok := rawOutput(root, "rev-parse", "--show-prefix")
	if !ok {
		return nil
	}
	prefix = strings.TrimSuffix(prefix, "\n")
	var paths []string
	for _, entry := range strings.Split(out, "\x00") {
		if path, untracked := strings.CutPrefix(entry, "?? "); untracked {
			paths = append(paths, strings.TrimPrefix(path, prefix))
		}
	}
	slices.Sort(paths)
	return paths
}

// Resolve returns the full commit id ref points at, or false when it names
// no commit. The ^{commit} suffix makes an option-looking ref read as a
// revision, which fails, rather than as a flag to rev-parse.
func Resolve(root, ref string) (string, bool) {
	if !IsRepo(root) {
		return "", false
	}
	name, ok := output(root, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if !ok || !commitRE.MatchString(name) {
		return "", false
	}
	return name, true
}

// IsCurrentBranch reports whether root's checkout has local branch checked
// out. It compares full refs, so a same-named tag cannot change the answer.
func IsCurrentBranch(root, branch string) bool {
	out, ok := output(root, "rev-parse", "--symbolic-full-name", "HEAD")
	return ok && out == "refs/heads/"+branch
}

// LocalBranchTip returns the commit that the exact short local branch name
// points at, never a tag, remote branch or revision expression, or false
// when there is no such branch.
func LocalBranchTip(root, branch string) (string, bool) {
	if !IsRepo(root) {
		return "", false
	}
	ref := "refs/heads/" + branch
	listed, ok := rawOutput(root, "branch", "--all", "--format=%(refname)")
	if !ok || !slices.Contains(lines(listed), ref) {
		return "", false
	}
	return Resolve(root, ref)
}

// ShowFile returns the text of relpath (relative to root, which may sit below
// the repository top) as commit recorded it, or false when commit's tree has
// no such file. It reads the commit, never the working tree. commit must be
// a full commit id: anything else is refused with code "state".
func ShowFile(root, commit, relpath string) (string, bool, error) {
	res, err := run(root, "show", commit+":./"+relpath)
	if err != nil {
		return "", false, refusal(err)
	}
	if res.Code != 0 {
		return "", false, nil
	}
	return string(res.Stdout), true, nil
}

// AddingCommits returns the commits in commit's history that created
// relpath, newest first, at most limit (Python's default is 2000). Rename
// detection is off, so a file moved into a folder reads as created there.
func AddingCommits(root, commit, relpath string, limit int) []string {
	out, ok := rawOutput(root, "log", fmt.Sprintf("--max-count=%d", limit), "--format=%H",
		"--diff-filter=A", "--no-renames", commit, "--", relpath)
	if !ok {
		return nil
	}
	return strings.Fields(out)
}

// RefTips returns the commit each branch, remote branch and tag points at,
// newest first, each once, at most limit (Python's default is 1000). Stashes
// and other internal refs are left out: they hold uncommitted work.
func RefTips(root string, limit int) []string {
	// No --max-count: with it git walks past the tips into their parents.
	out, ok := rawOutput(root, "log", "--branches", "--remotes", "--tags", "--no-walk", "--format=%H")
	if !ok {
		return nil
	}
	// --no-walk prints each commit once, however many refs point at it.
	tips := strings.Fields(out)
	// Python's tips[:limit]: a negative limit drops that many from the end.
	if limit < 0 {
		limit = max(len(tips)+limit, 0)
	}
	return tips[:min(limit, len(tips))]
}

// TipsOutside returns the RefTips that commit's history does not contain, in
// RefTips order. commit must be a full commit id, or it fails with code
// "usage". When the reachability listing fails every tip is returned, since
// a tip that cannot be ruled out is read for itself.
func TipsOutside(root, commit string, limit int) ([]string, error) {
	if !commitRE.MatchString(commit) {
		return nil, &serrors.SlicerError{Code: "usage", Message: fmt.Sprintf("%q is not a full commit name", commit)}
	}
	tips := RefTips(root, limit)
	out, ok := rawOutput(root, "log", "--branches", "--remotes", "--tags", "--simplify-by-decoration",
		// Naming the refs overrides a user's log.excludeDecoration, which would hide tips.
		"--decorate-refs=refs/heads/", "--decorate-refs=refs/remotes/", "--decorate-refs=refs/tags/",
		"--format=%H", "--not", commit)
	if !ok {
		return tips, nil
	}
	outside := make(map[string]bool)
	for _, c := range strings.Fields(out) {
		outside[c] = true
	}
	var kept []string
	for _, tip := range tips {
		if outside[tip] {
			kept = append(kept, tip)
		}
	}
	return kept, nil
}

// MergeBase returns the best common ancestor of two full commit ids, or
// false when they share none. Anything but two full ids is refused with code
// "state".
func MergeBase(root, commit, other string) (string, bool, error) {
	res, err := run(root, "merge-base", commit, other)
	if err != nil {
		return "", false, refusal(err)
	}
	name := strings.TrimSpace(string(res.Stdout))
	if res.Code != 0 || !commitRE.MatchString(name) {
		return "", false, nil
	}
	return name, true, nil
}

// IsAncestor reports whether commit is descendant or reachable from it (both
// full commit ids): exactly then their best common ancestor is commit.
func IsAncestor(root, commit, descendant string) (bool, error) {
	base, _, err := MergeBase(root, commit, descendant)
	if err != nil {
		return false, err
	}
	return base == commit, nil
}

// ClaimOwnerEnv names the environment variable that sets who a claim or a
// lifecycle action names, after a per-call owner.
const ClaimOwnerEnv = "SLICER_CLAIM_OWNER"

// named returns value trimmed; empty means "fall through to the next
// source". A value with a line break fails with code "usage" rather than
// being cut, since keeping only its first line would record another name.
func named(value, source string) (string, error) {
	chosen := strings.TrimSpace(value)
	if strings.ContainsAny(chosen, "\n\r") {
		return "", &serrors.SlicerError{Code: "usage", Message: source + " must be one line"}
	}
	return chosen, nil
}

// firstLine returns s up to its first line boundary, using the boundaries of
// Python's str.splitlines.
func firstLine(s string) string {
	if i := strings.IndexAny(s, "\n\r\v\f\x1c\x1d\x1e\u0085  "); i >= 0 {
		return s[:i]
	}
	return s
}

// Identity returns who a claim or a lifecycle action should name: override
// (a per-call --owner), then SLICER_CLAIM_OWNER, then configured (the
// claim_owner setting, first line), then git user.name, then the name of the
// worktree that contains root, then root's own name ("unknown" when it has
// none). Blank values fall through; a multi-line override or environment
// value fails with code "usage".
func Identity(root, configured, override string) (string, error) {
	for _, s := range []struct{ value, source string }{
		{override, "--owner"},
		{os.Getenv(ClaimOwnerEnv), ClaimOwnerEnv},
	} {
		chosen, err := named(s.value, s.source)
		if err != nil {
			return "", err
		}
		if chosen != "" {
			return chosen, nil
		}
	}
	if chosen := strings.TrimSpace(configured); chosen != "" {
		return strings.TrimSpace(firstLine(chosen)), nil
	}
	if IsRepo(root) {
		if out, ok := rawOutput(root, "config", "--get", "user.name"); ok && strings.TrimSpace(out) != "" {
			return strings.TrimSpace(firstLine(out)), nil
		}
		// A worktree at / has no name (Python's Path.name is empty).
		if here, ok := WorktreeRoot(root); ok && pathName(here) != "" {
			return pathName(here), nil
		}
	}
	if name := pathName(root); name != "" {
		return name, nil
	}
	return "unknown", nil
}

// pathName returns the last element of path like Python's Path.name: empty
// for "/" and ".".
func pathName(path string) string {
	name := filepath.Base(filepath.Clean(path))
	if name == "/" || name == "." {
		return ""
	}
	return name
}

// driverConfigured reports whether git config sets a non-blank
// merge.NAME.driver for root. An unset driver, a non-repository and a failed
// query all read as not configured.
func driverConfigured(root, name string) bool {
	out, ok := output(root, "config", "--get", "merge."+name+".driver")
	return ok && out != ""
}

// RenderDriverConfigured reports whether the slicer-generated render merge
// driver is configured for root's clone.
func RenderDriverConfigured(root string) bool { return driverConfigured(root, "slicer-generated") }

// IndexDriverConfigured reports whether the slicer-index merge driver for
// index.json is configured for root's clone.
func IndexDriverConfigured(root string) bool { return driverConfigured(root, "slicer-index") }

// RelayRolesDriverConfigured reports whether the slicer-relay-roles merge
// driver for relay-roles.json is configured for root's clone.
func RelayRolesDriverConfigured(root string) bool {
	return driverConfigured(root, "slicer-relay-roles")
}

// SliceDriverConfigured reports whether the slicer-slice merge driver for
// slice JSON is configured for root's clone.
func SliceDriverConfigured(root string) bool { return driverConfigured(root, "slicer-slice") }

// ItemDriverConfigured reports whether the slicer-items merge driver for item
// files is configured for root's clone.
func ItemDriverConfigured(root string) bool { return driverConfigured(root, "slicer-items") }

// MergeFile three-way merges three files and returns the conflict count and
// the merged text, with conflicts left in it as markers labelled ours, base
// and theirs. Nothing is written. A git exit status above 127 (or a signal),
// or a git that cannot be started, fails with code "io".
func MergeFile(cwd, base, ours, theirs string) (int, string, error) {
	res, err := run(cwd, "merge-file", "-p", "-L", "ours", "-L", "base", "-L", "theirs", ours, base, theirs)
	if err != nil {
		// The argv is a fixed allowlisted form, so this is git failing to start.
		return 0, "", &serrors.SlicerError{Code: "io", Message: "git merge-file failed: " + err.Error()}
	}
	if res.Code > 127 || res.Code < 0 {
		detail := strings.TrimSpace(string(res.Stderr))
		if detail == "" {
			detail = fmt.Sprint(res.Code)
		}
		return 0, "", &serrors.SlicerError{Code: "io", Message: "git merge-file failed: " + detail}
	}
	return res.Code, string(res.Stdout), nil
}

// currentBranch returns the short name of the branch root's checkout has
// checked out, or false when HEAD is detached or unreadable.
func currentBranch(root string) (string, bool) {
	name, ok := output(root, "rev-parse", "--abbrev-ref", "HEAD")
	if !ok || name == "" || name == "HEAD" {
		return "", false
	}
	return name, true
}

// otherRef returns the branch name to show for ref, or false when ref is not
// a branch or is this checkout's own branch. A remote ref drops its remote
// segment for the comparison (origin/feature/S02 while on feature/S02).
func otherRef(ref, current string, hasCurrent bool) (string, bool) {
	if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		if hasCurrent && name == current {
			return "", false
		}
		return name, true
	}
	if rest, ok := strings.CutPrefix(ref, "refs/remotes/"); ok {
		_, name, found := strings.Cut(rest, "/")
		if !found || (hasCurrent && name == current) {
			return "", false
		}
		return rest, true
	}
	return "", false
}

// Elsewhere returns the other worktrees and branches whose names refer to
// itemID as a whole word, as sorted "worktree PATH" and "branch NAME"
// entries. The checkout it runs in (its worktree, its branch and a remote of
// that branch) is not elsewhere. An empty itemID, a non-repository or a
// failed query yields nothing.
func Elsewhere(root, itemID string) []string {
	if itemID == "" || !IsRepo(root) {
		return nil
	}
	pattern := regexp.MustCompile(`\b` + regexp.QuoteMeta(itemID) + `\b`)
	current, hasCurrent := currentBranch(root)
	here, _ := WorktreeRoot(root) // "" when root is in no worktree
	var names []string
	for _, e := range worktreeEntries(root) {
		if e.Path == here {
			continue
		}
		if pattern.MatchString(filepath.ToSlash(e.Path)) {
			names = append(names, "worktree "+e.Path)
		}
	}
	if listed, ok := rawOutput(root, "branch", "--all", "--format=%(refname)"); ok {
		for _, ref := range lines(listed) {
			if short, ok := otherRef(ref, current, hasCurrent); ok && pattern.MatchString(short) {
				names = append(names, "branch "+short)
			}
		}
	}
	// Each worktree path and each ref appears once in git's listings, so
	// the entries are already distinct.
	slices.Sort(names)
	return names
}

// buildRevision returns the vcs.revision recorded in the running binary's
// build information, or "" when there is none.
var buildRevision = func() string {
	info, _ := debug.ReadBuildInfo()
	return revisionFromBuildInfo(info)
}

func revisionFromBuildInfo(info *debug.BuildInfo) string {
	if info == nil {
		return ""
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			return s.Value
		}
	}
	return ""
}

// CodeLocationWarning returns a warning when the running binary was built
// from a commit of root's repository other than the commit checked out at
// root, and "" otherwise. See codeLocationWarning for when it stays silent.
func CodeLocationWarning(root string) string {
	return codeLocationWarning(root, buildRevision())
}

// codeLocationWarning warns when revision names a commit in root's
// repository and differs from root's HEAD. It stays silent when
// SLICER_NO_CODE_WARNING is set to a non-empty value, when revision is empty
// or not an object id, when root is not in a repository, and when revision is
// not a commit there.
func codeLocationWarning(root, revision string) string {
	if os.Getenv("SLICER_NO_CODE_WARNING") != "" {
		return ""
	}
	if !commitRE.MatchString(revision) || !IsRepo(root) {
		return ""
	}
	if _, ok := output(root, "rev-parse", "--verify", "--quiet", revision+"^{commit}"); !ok {
		return ""
	}
	head, ok := output(root, "rev-parse", "HEAD")
	if !ok || head == revision {
		return ""
	}
	return "warning: this slicer binary was built from commit " + revision +
		", but the project at " + root + " has " + head +
		" checked out; set SLICER_NO_CODE_WARNING=1 to silence this warning"
}
