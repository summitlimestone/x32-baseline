package repo

import (
	"bufio"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
)

// Starting a process is cheap on Linux but slow on Windows (tens of
// milliseconds, more with antivirus), and the history view needs to read
// hundreds of file versions. So file contents at a commit are read through
// one long-running `git cat-file --batch`, and the changes in many commits
// are listed by a single `git diff-tree --stdin`.

// catFile is a running `git cat-file --batch`.
type catFile struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

// isHash reports whether rev is a full object id. Only those go through the
// batch reader: what they point at never changes, whereas a name like HEAD
// could be resolved from refs the long-running process has cached.
func isHash(rev string) bool {
	if len(rev) != 40 && len(rev) != 64 {
		return false
	}
	for _, c := range rev {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

func (r *Repo) catFileProc() (*catFile, error) {
	if r.batch == nil {
		r.batch = &catFile{}
	}
	b := r.batch
	if b.cmd != nil {
		return b, nil
	}
	cmd := r.command(nil, "cat-file", "--batch")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	b.cmd, b.in, b.out = cmd, in, bufio.NewReaderSize(out, 64<<10)
	return b, nil
}

func (b *catFile) stop() {
	if b.cmd == nil {
		return
	}
	b.in.Close()
	b.cmd.Process.Kill()
	b.cmd.Wait()
	b.cmd = nil
}

// showBatch reads rev:path with the batch reader. found is false if the file
// doesn't exist at rev; err is set only if the reader itself failed.
func (r *Repo) showBatch(rev, path string) (content string, found bool, err error) {
	r.batchMu.Lock()
	defer r.batchMu.Unlock()
	b, err := r.catFileProc()
	if err != nil {
		return "", false, err
	}
	fail := func(err error) (string, bool, error) {
		b.stop()
		return "", false, err
	}
	if _, err := io.WriteString(b.in, rev+":"+path+"\n"); err != nil {
		return fail(err)
	}
	header, err := b.out.ReadString('\n')
	if err != nil {
		return fail(err)
	}
	// "<oid> <type> <size>" or "<name> missing" / "<name> ambiguous".
	f := strings.Fields(header)
	if len(f) != 3 {
		return "", false, nil
	}
	size, err := strconv.Atoi(f[2])
	if err != nil {
		return fail(fmt.Errorf("cat-file: bad header %q", header))
	}
	buf := make([]byte, size+1) // contents plus trailing newline
	if _, err := io.ReadFull(b.out, buf); err != nil {
		return fail(err)
	}
	if f[1] != "blob" {
		return "", true, nil // exists (e.g. a folder), like `git show` would say
	}
	return string(buf[:size]), true, nil
}

// Close stops the background git process, if one is running.
func (r *Repo) Close() {
	r.batchMu.Lock()
	defer r.batchMu.Unlock()
	if r.batch != nil {
		r.batch.stop()
	}
}

// ChangesInCommits lists the in-scope files each commit changed compared
// with its first parent, all in one git call. Commits that changed nothing
// in scope are absent from the result.
func (r *Repo) ChangesInCommits(commits []Commit) (map[string][]FileChange, error) {
	res := map[string][]FileChange{}
	if len(commits) == 0 {
		return res, nil
	}
	var in strings.Builder
	for _, c := range commits {
		in.WriteString(c.Hash)
		if c.Parent != "" {
			in.WriteString(" " + c.Parent)
		}
		in.WriteByte('\n')
	}
	args := append([]string{"diff-tree", "--stdin", "--root", "-r", "-M", "--name-status", "-z", "--"}, Scope...)
	cmd := r.command(nil, args...)
	cmd.Stdin = strings.NewReader(in.String())
	out, err := r.run(cmd, args)
	if err != nil {
		return nil, err
	}
	// Each commit is "<hash>\0" followed by its status records.
	var cur string
	var fields []string
	flush := func() {
		if cur != "" {
			res[cur] = parseNameStatus(fields)
		}
	}
	for _, f := range strings.Split(strings.TrimSuffix(out, "\x00"), "\x00") {
		if isHash(f) {
			flush()
			cur, fields = f, nil
			continue
		}
		fields = append(fields, f)
	}
	flush()
	return res, nil
}
