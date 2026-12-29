// Command leapmux-import-legacy copies the open chats of a LeapMux 0.0.1-dev
// 89f7a2a installation into a new one. See README.md for the run order.
package main

import (
	"context"
	"encoding/gob"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
)

const usage = `Usage:
  leapmux-import-legacy hub    --old-hub hub.db --old-key encryption.key
                               --old-worker OLDID=worker.db --worker OLDID=NEWID
                               --new-hub-dir DIR --owner you@example.com --out transfer.bin
                               [--old-user USERNAME]
  leapmux-import-legacy worker --old-worker worker.db --new-worker-dir DIR --in transfer.bin

Repeat --old-worker and --worker once for each old Worker.
`

// transfer carries the Hub's publication of each chat to the Worker part.
type transfer struct {
	OwnerID string
	Chats   []publishedChat
}

type publishedChat struct {
	WorkerID string // the new id
	AgentID  string
	Request  []byte // leapmux.v1.TabPublication
	Response []byte // leapmux.v1.PublishTabResponse
}

// report counts what a run did, under the words that it prints.
type report struct {
	copied, present, skipped map[string]int
}

func newReport() *report {
	return &report{copied: map[string]int{}, present: map[string]int{}, skipped: map[string]int{}}
}

func (r *report) print(w io.Writer) {
	for _, group := range []struct {
		title  string
		counts map[string]int
	}{{"Copied", r.copied}, {"Already there", r.present}, {"Skipped", r.skipped}} {
		_, _ = fmt.Fprintf(w, "%s:\n", group.title)
		if len(group.counts) == 0 {
			_, _ = fmt.Fprintln(w, "  nothing")
		}
		for _, name := range slices.Sorted(maps.Keys(group.counts)) {
			_, _ = fmt.Fprintf(w, "  %6d  %s\n", group.counts[name], name)
		}
	}
}

// pairs collects a repeated KEY=VALUE flag.
type pairs map[string]string

func (p pairs) String() string { return "" }

func (p pairs) Set(text string) error {
	key, value, found := strings.Cut(text, "=")
	if !found || key == "" || value == "" {
		return errors.New("want OLDID=VALUE")
	}
	p[key] = value
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, os.Args[1:], os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "leapmux-import-legacy:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("name a part, hub or worker\n\n%s", usage)
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	required := map[string]*string{}
	path := func(name string) *string {
		value := flags.String(name, "", "")
		required[name] = value
		return value
	}

	var part func() (*report, error)
	switch args[0] {
	case "hub":
		p := hubImport{oldWorkers: pairs{}, workers: pairs{}}
		p.oldHub, p.oldKey, p.newHubDir = path("old-hub"), path("old-key"), path("new-hub-dir")
		p.owner, p.out = path("owner"), path("out")
		p.oldUser = flags.String("old-user", "", "")
		flags.Var(p.oldWorkers, "old-worker", "")
		flags.Var(p.workers, "worker", "")
		part = func() (*report, error) { return p.run(ctx) }
	case "worker":
		oldWorker, dir, in := path("old-worker"), path("new-worker-dir"), path("in")
		part = func() (*report, error) { return importWorker(ctx, *oldWorker, *dir, *in) }
	default:
		return fmt.Errorf("unknown part %q\n\n%s", args[0], usage)
	}
	if err := flags.Parse(args[1:]); err != nil {
		return fmt.Errorf("%w\n\n%s", err, usage)
	}
	for _, name := range slices.Sorted(maps.Keys(required)) {
		if *required[name] == "" {
			return fmt.Errorf("--%s is required\n\n%s", name, usage)
		}
	}
	result, err := part()
	if err != nil {
		return err
	}
	result.print(out)
	return nil
}

// copyDatabase copies an old database into dir and returns the copy, so that
// SQLite never writes beside the original. It copies the -wal file, which can
// hold the newest rows, and not the -shm file, which SQLite rebuilds from it.
func copyDatabase(source, dir string) (string, error) {
	target := filepath.Join(dir, "old.db")
	if err := copyFile(source, target); err != nil {
		return "", err
	}
	if err := copyFile(source+"-wal", target+"-wal"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return target, nil
}

func copyFile(source, target string) (err error) {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	_, err = io.Copy(out, in)
	return err
}

func (t *transfer) write(path string) (err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	return gob.NewEncoder(file).Encode(t)
}

func readTransfer(path string) (*transfer, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	var t transfer
	if err := gob.NewDecoder(file).Decode(&t); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return &t, nil
}
