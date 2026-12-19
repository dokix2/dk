package environment

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/dokix2/dk/internal/adapters/gitexec"
	"github.com/dokix2/dk/internal/config"
)

var errRevision = errors.New("requested commit unavailable; fetch it in the environment repository first")
var idPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
var revisionPattern = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)

type Binding struct {
	ArchiveSHA256 string `json:"archive_sha256,omitempty"`
	Schema        int    `json:"schema"`
	Machine       string `json:"machine"`
	Dir           string `json:"directory"`
	Environment   string `json:"environment,omitempty"`
	File          string `json:"file,omitempty"`
	Origin        string `json:"origin,omitempty"`
	Revision      string `json:"revision,omitempty"`
}

func (b Binding) validate() error {
	if b.Schema != Schema || !idPattern.MatchString(b.Machine) || !filepath.IsAbs(b.Dir) || b.Dir == "/" || (b.Environment != "" && !idPattern.MatchString(b.Environment)) {
		return errors.New("invalid environment binding")
	}
	if b.File != "" && (filepath.Base(b.File) != b.File || !strings.HasSuffix(b.File, ".toml") || b.Origin != "") {
		return errors.New("invalid environment file")
	}
	if (b.Origin == "") != (b.ArchiveSHA256 == "") || (b.Origin == "") != (b.Revision == "") || b.Origin != "" && (!validSHA256(b.ArchiveSHA256) || !allowedOrigin(b.Origin) || !revisionPattern.MatchString(b.Revision)) {
		return errors.New("invalid environment source")
	}
	return nil
}
func bindingPath(p config.Paths) string { return filepath.Join(p.Config, "environment.json") }
func ReadBinding(p config.Paths) (Binding, error) {
	var b Binding
	if err := checkMetadata(p.Config, bindingPath(p)); err != nil {
		return b, err
	}
	err := config.ReadJSON(bindingPath(p), &b)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return b, errors.New("environment not configured; run dk env bind --dir <repository> --machine <id>")
		}
		return b, errors.New("cannot read dk environment binding")
	}
	return b, b.validate()
}

// Bind only after validating the repository and machine. Do not modify the
// checkout on behalf of the user or silently switch an existing binding.
func Bind(ctx context.Context, p config.Paths, b Binding, replace bool) (string, error) {
	r, err := BindChange(ctx, p, b, replace, Request{Yes: true})
	return r.Revision, err
}

type BindingReport struct {
	Change
	Binding  Binding  `json:"binding"`
	Previous *Binding `json:"previous,omitempty"`
	Revision string   `json:"revision"`
}

func BindChange(ctx context.Context, p config.Paths, b Binding, replace bool, q Request) (BindingReport, error) {
	var result BindingReport
	if b.Dir == "" {
		return result, errors.New("supply a repository directory")
	}
	abs, err := filepath.Abs(b.Dir)
	if err != nil {
		return result, err
	}
	b.Dir, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return result, err
	}
	b.Schema = Schema
	snap, err := OpenSnapshot(ctx, p, b, "")
	if err != nil {
		return result, err
	}
	defer snap.Close()
	if _, err = Load(snap); err != nil {
		return result, err
	}
	if q.Yes {
		unlock, e := Lock(p)
		if e != nil {
			return result, e
		}
		defer unlock()
	}
	old, err := optionalBinding(p)
	if err != nil {
		return result, err
	}
	action := "bind"
	if old.Schema != 0 {
		result.Previous = &old
		if old == b {
			action = "noop"
		} else if !replace {
			return result, errors.New("existing environment binding differs; review it before using --replace")
		}
	}
	result.Revision, result.Binding = snap.Revision, b
	result.Change = Change{Schema: Schema, Action: action, Target: b.Machine, Detail: b.Dir,
		PlanID: digestJSON([]any{"env.bind", p.Config, old, b, snap.Revision, replace})}
	err = result.apply(q, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return saveBinding(p, old, b)
	})
	return result, err
}

type Snapshot struct {
	archive []byte
	Binding
	Root     string
	Revision string
}

func (s *Snapshot) Close() {
	if s.Root != "" {
		_ = os.RemoveAll(s.Root)
		s.Root = ""
	}
}

func git(ctx context.Context, p config.Paths, dir string, maxBytes int, args ...string) ([]byte, error) {
	return (gitexec.Client{Home: p.Home}).Run(ctx, dir, maxBytes, nil, args...)
}

func OpenSnapshot(ctx context.Context, p config.Paths, b Binding, revision string) (*Snapshot, error) {
	return openSnapshot(ctx, p, b, revision, false)
}

func openSnapshot(ctx context.Context, p config.Paths, b Binding, revision string, remoteRequest bool) (*Snapshot, error) {
	repository := b.Dir
	if err := b.validate(); err != nil {
		return nil, err
	}
	if revision != "" && !revisionPattern.MatchString(revision) {
		return nil, errors.New("expected a full git commit ID")
	}
	if b.File != "" {
		return fileSnapshot(b, revision)
	}
	if b.Origin != "" {
		return cachedSnapshot(ctx, p, b, revision, remoteRequest)
	}
	actual, err := filepath.EvalSymlinks(b.Dir)
	if err != nil || b.Dir != actual {
		return nil, errors.New("environment directory changed; review the binding")
	}
	root, err := git(ctx, p, b.Dir, 4096, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, errors.New("environment directory must be the root of a Git working tree")
	}
	if strings.TrimSpace(string(root)) != actual {
		return nil, errors.New("bind the repository root, not a subdirectory")
	}
	if revision == "" {
		head, err := git(ctx, p, b.Dir, 128, "rev-parse", "--verify", "HEAD^{commit}")
		if err != nil {
			return nil, errors.New("commit the environment files before use")
		}
		revision = strings.TrimSpace(string(head))
		if !revisionPattern.MatchString(revision) {
			return nil, errors.New("invalid git commit ID")
		}
		st, err := git(ctx, p, b.Dir, 1<<20, "status", "--porcelain", "--untracked-files=normal")
		if err != nil || len(st) > 0 {
			return nil, errors.New("working tree is dirty or unreadable; commit reviewed changes or pass --revision <commit>")
		}
	} else {
		obj, err := git(ctx, p, b.Dir, 128, "cat-file", "-t", revision)
		if err != nil || strings.TrimSpace(string(obj)) != "commit" {
			if !remoteRequest {
				return nil, errRevision
			}
			temp, err := fetchRevision(ctx, p, b.Dir, revision)
			if err != nil {
				return nil, err
			}
			defer os.RemoveAll(temp)
			repository = temp
		}
	}
	return commitSnapshot(ctx, p, b, repository, revision)
}

func commitSnapshot(ctx context.Context, p config.Paths, b Binding, repository, revision string) (*Snapshot, error) {
	// Never execute the working tree or copy untracked credentials. The private
	// snapshot ends at command exit; persistent links into it are forbidden.
	dir, err := os.MkdirTemp("", "dk-env-")
	if err != nil {
		return nil, err
	}
	s := &Snapshot{Binding: b, Root: dir, Revision: revision}
	if err = extractCommit(ctx, p, repository, revision, dir); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Only a machine explicitly selected by a controller may obtain a missing
// commit this way. Trust the *bound target's* origin, never a URL sent by
// the controller. No worktree, branch or authentication setting is changed.
func fetchRevision(ctx context.Context, p config.Paths, dir, sha string) (string, error) {
	data, err := git(ctx, p, dir, 4096, "config", "--local", "--no-includes", "--get", "remote.origin.url")
	if err != nil {
		return "", errRevision
	}
	origin := strings.TrimSpace(string(data))
	if !allowedOrigin(origin) {
		return "", errRevision
	}
	return fetchCommit(ctx, p, origin, sha)
}

func allowedOrigin(origin string) bool { return gitexec.AllowedOrigin(origin) }

func fetchCommit(ctx context.Context, p config.Paths, origin, ref string) (string, error) {
	dir, err := (gitexec.Client{Home: p.Home}).Fetch(ctx, origin, ref)
	if err != nil {
		return "", errRevision
	}
	return dir, nil
}

// Init writes a reviewable starter, never commits or contacts a remote.
func Init(ctx context.Context, p config.Paths, dir, machine string) error {
	_, err := InitChange(ctx, p, dir, machine, Request{Yes: true})
	return err
}

func InitChange(ctx context.Context, p config.Paths, dir, machine string, q Request) (Change, error) {
	if dir == "" || !idPattern.MatchString(machine) {
		return Change{}, errors.New("supply --dir and a valid --machine")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Change{}, err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return Change{}, err
	}
	dir = filepath.Join(parent, filepath.Base(abs))
	if _, err = os.Lstat(dir); !os.IsNotExist(err) {
		return Change{}, errors.New("choose a new environment directory")
	}
	r := Change{Schema: Schema, Action: "init", Target: dir, Detail: machine, PlanID: digestJSON([]any{"env.init", Schema, dir, machine})}
	err = r.apply(q, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return initRepository(ctx, p, dir, machine)
	})
	return r, err
}
func initRepository(ctx context.Context, p config.Paths, dir, machine string) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return fmt.Errorf("choose a new environment directory: %w", err)
	}
	if _, err := git(ctx, p, dir, 4096, "init", "--template=", "-q"); err != nil {
		return errors.New("git init failed; check Git installation")
	}
	for file, body := range map[string]string{
		"dk.toml":    "schema = 1\n",
		"mise.toml":  fmt.Sprintf("[tools]\n# node = \"24\"\n\n[bootstrap.remote.hosts.%q]\nhost = %q\n", machine, machine),
		".gitignore": ".env\n.env.*\n*.key\n*.pem\nsecrets.*\n/local/\n.DS_Store\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0600); err != nil {
			return err
		}
	}
	return nil
}

// Read only Git blobs from the selected commit. A local info/attributes file
// can rewrite "git archive" output, including omitting a host's entire profile.
type blob struct {
	name, hash string
	size       int
	executable bool
}

func parseTree(list []byte) ([]blob, error) {
	var files []blob
	total := 0
	for len(list) > 0 {
		entry, tail, ok := bytes.Cut(list, []byte{0})
		if !ok || len(files) >= 4096 {
			return nil, errors.New("invalid tree or too many environment files")
		}
		list = tail
		head, name, ok := strings.Cut(string(entry), "\t")
		fields := strings.Fields(head)
		if !ok || len(fields) != 4 || fields[1] != "blob" || (fields[0] != "100644" && fields[0] != "100755") || !revisionPattern.MatchString(fields[2]) {
			return nil, errors.New("expected regular files in the environment commit")
		}
		if !filepath.IsLocal(name) || filepath.Clean(name) != name || name == "." || strings.ContainsAny(name, "\t\r\n\\") || strings.Contains("/"+strings.ToLower(name)+"/", "/.git/") {
			return nil, errors.New("unsafe environment file path")
		}
		n, err := strconv.Atoi(fields[3])
		if err != nil || n < 0 || n > (32<<20)-total {
			return nil, errors.New("environment files exceed 32 MiB")
		}
		total += n
		files = append(files, blob{name: name, hash: fields[2], size: n, executable: fields[0] == "100755"})
	}
	return files, nil
}

func extractCommit(ctx context.Context, p config.Paths, repository, revision, dir string) error {
	return extractTree(ctx, p, repository, revision, dir, nil)
}

func extractTree(ctx context.Context, p config.Paths, repository, revision, dir string, validate func([]blob) error) error {
	list, err := git(ctx, p, repository, 4<<20, "ls-tree", "-rlz", "--full-tree", revision)
	if err != nil {
		return errors.New("unable to read environment tree")
	}
	files, err := parseTree(list)
	if err != nil {
		return err
	}
	if validate != nil {
		if err = validate(files); err != nil {
			return err
		}
	}
	var in strings.Builder
	for _, f := range files {
		in.WriteString(f.hash + "\n")
	}
	data, err := (gitexec.Client{Home: p.Home}).Run(ctx, repository, 33<<20, strings.NewReader(in.String()), "cat-file", "--batch")
	if err != nil {
		return errors.New("unable to read environment files")
	}
	for _, f := range files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		head, body, ok := bytes.Cut(data, []byte{'\n'})
		if !ok || string(head) != f.hash+" blob "+strconv.Itoa(f.size) || len(body) <= f.size || body[f.size] != '\n' {
			return errors.New("unexpected Git blob")
		}
		dst := filepath.Join(dir, f.name)
		if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return errors.New("conflicting environment file paths")
		}
		_, writeErr := out.Write(body[:f.size])
		if err = errors.Join(writeErr, out.Close()); err != nil {
			return err
		}
		data = body[f.size+1:]
	}
	if len(data) != 0 {
		return errors.New("unexpected Git data")
	}
	return nil
}
